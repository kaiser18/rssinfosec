package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	htmlparser "golang.org/x/net/html"
)

type FeedSource struct {
	Name string
	URL  string
	Kind SourceKind
}

type SourceKind string

const (
	RSSSource SourceKind = "rss"
	JobSource SourceKind = "jobs"
)

type ArticleCategory string

const (
	NewsCategory  ArticleCategory = "news"
	VideoCategory ArticleCategory = "video"
	JobCategory   ArticleCategory = "job"
)

type Article struct {
	Title       string
	URL         string
	Source      string
	FeedURL     string
	Published   time.Time
	Description string
	Category    ArticleCategory
}

type PageData struct {
	Articles       []Article
	Jobs           []Article
	New            []Article
	Videos         []Article
	Updated        time.Time
	Sources        int
	Failed         int
	SourceNames    []string
	RefreshSources []FeedSource
	FailedSources  []SourceHealth
	Loading        bool
}

type SourceHealth struct {
	Name                string
	URL                 string
	Checked             time.Time
	Error               string
	DurationMillis      int64
	ConsecutiveFailures int
	HTTPStatus          int
	LastSuccess         time.Time
}

type App struct {
	sources    []FeedSource
	jobSources []FeedSource
	client     *http.Client
	mu         sync.RWMutex
	articles   []Article
	updated    time.Time
	loading    bool
	failed     int
	health     map[string]SourceHealth
	validators map[string]httpValidator
	store      *Store
	refreshing map[string]bool
	workers    int
	ctx        context.Context
}

type httpValidator struct {
	etag         string
	lastModified string
}

type fetchResult struct {
	source   FeedSource
	articles []Article
	err      error
	duration time.Duration
}

type sourceHTTPError struct {
	status int
	err    error
}

func (e sourceHTTPError) Error() string { return e.err.Error() }
func (e sourceHTTPError) Unwrap() error { return e.err }

var feedEntities = map[string]string{
	"nbsp":   "\u00a0",
	"ndash":  "\u2013",
	"mdash":  "\u2014",
	"hellip": "\u2026",
	"ldquo":  "\u201c",
	"rdquo":  "\u201d",
	"lsquo":  "\u2018",
	"rsquo":  "\u2019",
}

var errNotModified = errors.New("source not modified")

type opml struct {
	XMLName xml.Name `xml:"opml"`
	Body    struct {
		Outlines []struct {
			Title string `xml:"title,attr"`
			Text  string `xml:"text,attr"`
			URL   string `xml:"xmlUrl,attr"`
		} `xml:"outline"`
	} `xml:"body"`
}

type feedDocument struct {
	XMLName xml.Name    `xml:""`
	Title   string      `xml:"channel>title"`
	Items   []rssItem   `xml:"channel>item"`
	Entries []atomEntry `xml:"entry"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	Description string `xml:"description"`
	Summary     string `xml:"summary"`
	Published   string `xml:"pubDate"`
	Updated     string `xml:"updated"`
	Enclosures  []struct {
		URL  string `xml:"url,attr"`
		Type string `xml:"type,attr"`
	} `xml:"enclosure"`
}

type atomEntry struct {
	Title string `xml:"title"`
	Links []struct {
		Href string `xml:"href,attr"`
		Type string `xml:"type,attr"`
	} `xml:"link"`
	Summary string `xml:"summary"`
	Content string `xml:"content"`
	Updated string `xml:"updated"`
	ID      string `xml:"id"`
}

func main() {
	path := os.Getenv("OPML_FILE")
	if path == "" {
		path = "allinfosecnews_sources.opml"
	}
	sources, err := loadSources(path)
	if err != nil {
		log.Fatal(err)
	}
	databasePath := os.Getenv("DB_PATH")
	if databasePath == "" {
		databasePath = "rssinfosec.db"
	}
	store, err := OpenStore(databasePath)
	if err != nil {
		log.Fatal(err)
	}
	workerCount := 16
	if configuredWorkers, parseErr := strconv.Atoi(os.Getenv("FETCH_WORKERS")); parseErr == nil && configuredWorkers > 0 {
		workerCount = configuredWorkers
	}
	defer store.Close()
	cachedArticles, err := store.LoadArticles()
	if err != nil {
		log.Fatal(err)
	}
	cachedHealth, err := store.LoadHealth()
	if err != nil {
		log.Fatal(err)
	}
	cachedValidators, err := store.LoadValidators()
	if err != nil {
		log.Fatal(err)
	}
	failedSources := 0
	for _, source := range cachedHealth {
		if source.Error != "" {
			failedSources++
		}
	}

	app := &App{
		sources: sources,
		jobSources: []FeedSource{
			{Name: "Infostud · IT jobs", URL: "https://poslovi.infostud.com/oglasi-za-posao/it", Kind: JobSource},
		},
		client:     &http.Client{Timeout: 12 * time.Second},
		articles:   cachedArticles,
		health:     cachedHealth,
		validators: cachedValidators,
		refreshing: make(map[string]bool),
		store:      store,
		workers:    workerCount,
		failed:     failedSources,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app.ctx = ctx
	go app.refresh(ctx)
	go app.refreshLoop(ctx, 30*time.Minute)
	tmpl := template.Must(template.New("index.html").Funcs(template.FuncMap{
		"relativeTime": relativeTime,
		"formatDate": func(t time.Time) string {
			if t.IsZero() {
				return "Undated"
			}
			return t.Format("02 Jan 2006 · 15:04")
		},
	}).ParseFiles("templates/index.html"))
	mux := http.NewServeMux()
	mux.HandleFunc("/", app.indexHandler(tmpl))
	mux.HandleFunc("/refresh", app.refreshHandler)
	mux.HandleFunc("/health", app.healthHandler)
	mux.HandleFunc("/api/sources", app.sourcesAPIHandler)
	mux.HandleFunc("/api/articles", app.articlesAPIHandler)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{Addr: addr, Handler: logging(mux)}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("server shutdown: %v", err)
		}
	}()
	log.Printf("rssinfosec listening on http://localhost%s (%d sources)", addr, len(sources))
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func (a *App) refreshLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			a.refresh(ctx)
		case <-ctx.Done():
			return
		}
	}
}

func (a *App) sourceByURL(rawURL string) (FeedSource, bool) {
	for _, source := range append(append([]FeedSource(nil), a.sources...), a.jobSources...) {
		if source.URL == rawURL {
			return source, true
		}
	}
	return FeedSource{}, false
}

func (a *App) refreshSource(ctx context.Context, rawURL string) {
	source, ok := a.sourceByURL(rawURL)
	if !ok {
		return
	}
	a.mu.Lock()
	if a.loading || a.refreshing[source.URL] {
		a.mu.Unlock()
		return
	}
	a.refreshing[source.URL] = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.refreshing, source.URL)
		a.mu.Unlock()
	}()
	started := time.Now()
	articles, err := a.fetchFeed(ctx, source)
	a.mu.RLock()
	previous := a.health[source.URL]
	a.mu.RUnlock()
	health := SourceHealth{Name: source.Name, URL: source.URL, Checked: time.Now(), DurationMillis: time.Since(started).Milliseconds(), LastSuccess: previous.LastSuccess}
	if err != nil {
		health.Error = err.Error()
		health.ConsecutiveFailures = previous.ConsecutiveFailures + 1
		var httpError sourceHTTPError
		if errors.As(err, &httpError) {
			health.HTTPStatus = httpError.status
		}
	} else {
		health.LastSuccess = health.Checked
	}
	a.mu.Lock()
	a.health[source.URL] = health
	if err != nil {
		a.mu.Unlock()
		a.persist()
		return
	}
	remaining := make([]Article, 0, len(a.articles)+len(articles))
	for _, article := range a.articles {
		if article.FeedURL != source.URL && article.Source != source.Name {
			remaining = append(remaining, article)
		}
	}
	remaining = dedupeArticles(append(remaining, articles...))
	sort.SliceStable(remaining, func(i, j int) bool { return remaining[i].Published.After(remaining[j].Published) })
	if len(remaining) > 150 {
		remaining = remaining[:150]
	}
	a.articles = remaining
	a.updated = time.Now()
	a.mu.Unlock()
	a.persist()
}

func loadSources(path string) ([]FeedSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read OPML: %w", err)
	}
	var document opml
	if err := xml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("parse OPML: %w", err)
	}
	seen := map[string]bool{}
	var sources []FeedSource
	for _, outline := range document.Body.Outlines {
		url := strings.TrimSpace(outline.URL)
		if strings.Contains(strings.ToLower(url), "reddit.com/r/") && !strings.HasSuffix(strings.TrimRight(url, "/"), ".rss") {
			url = strings.TrimRight(url, "/") + "/.rss"
		}
		if url == "" || seen[url] {
			continue
		}
		name := strings.TrimSpace(outline.Title)
		if name == "" {
			name = strings.TrimSpace(outline.Text)
		}
		kind := sourceKind(name, url)
		sources = append(sources, FeedSource{Name: name, URL: url, Kind: kind})
		seen[url] = true
	}
	return sources, nil
}

func (a *App) refresh(ctx context.Context) {
	a.mu.Lock()
	if a.loading {
		a.mu.Unlock()
		return
	}
	a.loading = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.loading = false; a.mu.Unlock() }()

	feedSources := append(append([]FeedSource(nil), a.sources...), a.jobSources...)
	results := a.fetchSources(ctx, feedSources)
	a.mu.RLock()
	all := append([]Article(nil), a.articles...)
	a.mu.RUnlock()
	failed := 0
	for result := range results {
		a.processFetchResult(result, &all, &failed)
	}
	a.mu.Lock()
	a.failed = failed
	a.updated = time.Now()
	a.mu.Unlock()
	a.persist()
}

func (a *App) fetchSources(ctx context.Context, sources []FeedSource) <-chan fetchResult {
	jobs := make(chan FeedSource)
	results := make(chan fetchResult)
	var workers sync.WaitGroup
	for i := 0; i < a.workers; i++ {
		workers.Go(func() {
			for source := range jobs {
				started := time.Now()
				articles, err := a.fetchFeed(ctx, source)
				results <- fetchResult{source: source, articles: articles, err: err, duration: time.Since(started)}
			}
		})
	}
	go func() {
		for _, source := range sources {
			jobs <- source
		}
		close(jobs)
		workers.Wait()
		close(results)
	}()
	return results
}

func (a *App) processFetchResult(result fetchResult, all *[]Article, failed *int) {
	a.mu.RLock()
	previous := a.health[result.source.URL]
	a.mu.RUnlock()
	health := SourceHealth{Name: result.source.Name, URL: result.source.URL, Checked: time.Now(), DurationMillis: result.duration.Milliseconds(), LastSuccess: previous.LastSuccess}
	if errors.Is(result.err, errNotModified) {
		health.LastSuccess = health.Checked
		health.ConsecutiveFailures = 0
	} else if result.err != nil {
		health.Error = result.err.Error()
		health.ConsecutiveFailures = previous.ConsecutiveFailures + 1
		var httpError sourceHTTPError
		if errors.As(result.err, &httpError) {
			health.HTTPStatus = httpError.status
		}
		*failed++
	} else {
		health.LastSuccess = health.Checked
		health.ConsecutiveFailures = 0
		*all = removeSourceArticles(*all, result.source)
		*all = dedupeArticles(append(*all, result.articles...))
		sort.SliceStable(*all, func(i, j int) bool { return (*all)[i].Published.After((*all)[j].Published) })
		if len(*all) > 150 {
			*all = (*all)[:150]
		}
	}
	a.mu.Lock()
	a.health[result.source.URL] = health
	if result.err == nil {
		a.articles = append([]Article(nil), (*all)...)
	}
	a.failed = *failed
	a.updated = time.Now()
	a.mu.Unlock()
}

func (a *App) persist() {
	if a.store == nil {
		return
	}
	a.mu.RLock()
	articles := append([]Article(nil), a.articles...)
	health := make(map[string]SourceHealth, len(a.health))
	for url, source := range a.health {
		health[url] = source
	}
	validators := make(map[string]httpValidator, len(a.validators))
	for url, validator := range a.validators {
		validators[url] = validator
	}
	a.mu.RUnlock()
	if err := a.store.ReplaceArticles(articles); err != nil {
		log.Printf("persist articles: %v", err)
	}
	if err := a.store.ReplaceHealth(health); err != nil {
		log.Printf("persist source health: %v", err)
	}
	if err := a.store.ReplaceValidators(validators); err != nil {
		log.Printf("persist HTTP validators: %v", err)
	}
}

func dedupeArticles(articles []Article) []Article {
	seen := make(map[string]bool, len(articles))
	unique := make([]Article, 0, len(articles))
	for _, article := range articles {
		key := canonicalURL(article.URL)
		if key == "" {
			key = strings.ToLower(article.Source + "\x00" + clean(article.Title))
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, article)
	}
	return unique
}

func removeSourceArticles(articles []Article, source FeedSource) []Article {
	remaining := articles[:0]
	for _, article := range articles {
		if article.FeedURL != source.URL && article.Source != source.Name {
			remaining = append(remaining, article)
		}
	}
	return remaining
}

func canonicalURL(raw string) string {
	parsed, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return ""
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	query := parsed.Query()
	for key := range query {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "utm_") || lower == "gclid" || lower == "fbclid" {
			query.Del(key)
		}
	}
	parsed.RawQuery = query.Encode()
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return parsed.String()
}

func (a *App) fetchFeed(ctx context.Context, source FeedSource) ([]Article, error) {
	if source.Kind == JobSource {
		return a.fetchJobs(ctx, source)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rssinfosec/1.0 (+https://localhost)")
	a.mu.RLock()
	validator := a.validators[source.URL]
	a.mu.RUnlock()
	if validator.etag != "" {
		req.Header.Set("If-None-Match", validator.etag)
	}
	if validator.lastModified != "" {
		req.Header.Set("If-Modified-Since", validator.lastModified)
	}
	response, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified {
		return nil, errNotModified
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, sourceHTTPError{status: response.StatusCode, err: fmt.Errorf("%s returned HTTP %d", source.URL, response.StatusCode)}
	}
	a.mu.Lock()
	a.validators[source.URL] = httpValidator{etag: response.Header.Get("ETag"), lastModified: response.Header.Get("Last-Modified")}
	a.mu.Unlock()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", source.URL, err)
	}
	if len(bytes.TrimSpace(payload)) == 0 {
		return nil, fmt.Errorf("%s returned an empty response", source.URL)
	}
	if looksLikeHTML(payload) {
		return nil, fmt.Errorf("%s returned HTML instead of RSS or Atom", source.URL)
	}
	document, err := decodeFeed(payload)
	if err != nil {
		if articles := parseMalformedFeed(payload, source); len(articles) > 0 {
			return articles, nil
		}
		return nil, fmt.Errorf("parse %s: %w", source.URL, err)
	}
	var articles []Article
	for _, item := range document.Items {
		url := strings.TrimSpace(item.Link)
		if url == "" {
			url = strings.TrimSpace(item.GUID)
		}
		date := parseDate(item.Published)
		if date.IsZero() {
			date = parseDate(item.Updated)
		}
		text := item.Description
		if text == "" {
			text = item.Summary
		}
		videoLink := false
		for _, enclosure := range item.Enclosures {
			videoLink = videoLink || strings.HasPrefix(strings.ToLower(enclosure.Type), "video/")
		}
		articles = append(articles, Article{
			Title: clean(item.Title), URL: url, Source: source.Name, FeedURL: source.URL, Published: date,
			Description: safeDescription(text), Category: articleCategory(item.Title, url, text, videoLink),
		})
	}
	for _, entry := range document.Entries {
		url := ""
		if len(entry.Links) > 0 {
			url = entry.Links[0].Href
		}
		if url == "" {
			url = entry.ID
		}
		text := entry.Summary
		if text == "" {
			text = entry.Content
		}
		videoLink := false
		for _, link := range entry.Links {
			videoLink = videoLink || strings.HasPrefix(strings.ToLower(link.Type), "video/")
		}
		articles = append(articles, Article{Title: clean(entry.Title), URL: url, Source: source.Name, FeedURL: source.URL, Published: parseDate(entry.Updated), Description: safeDescription(text), Category: articleCategory(entry.Title, url, text, videoLink)})
	}
	return articles, nil
}

func looksLikeHTML(payload []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(payload, []byte("\xef\xbb\xbf")))
	lower := bytes.ToLower(trimmed)
	return bytes.HasPrefix(lower, []byte("<!doctype html")) || bytes.HasPrefix(lower, []byte("<html"))
}

func parseMalformedFeed(payload []byte, source FeedSource) []Article {
	feedHTML := bytes.ReplaceAll(payload, []byte("<link>"), []byte("<feedlink>"))
	feedHTML = bytes.ReplaceAll(feedHTML, []byte("</link>"), []byte("</feedlink>"))
	document, err := htmlparser.Parse(bytes.NewReader(feedHTML))
	if err != nil {
		return nil
	}
	var articles []Article
	walkHTML(document, func(node *htmlparser.Node) {
		if node.Type != htmlparser.ElementNode || (node.Data != "item" && node.Data != "entry") {
			return
		}
		title := clean(feedNodeText(node, "title"))
		link := strings.TrimSpace(feedNodeText(node, "feedlink"))
		if node.Data == "entry" {
			link = feedNodeAttribute(node, "link", "href")
		}
		if title == "" || link == "" {
			return
		}
		description := feedNodeText(node, "description")
		if description == "" {
			description = feedNodeText(node, "summary")
		}
		date := parseDate(feedNodeText(node, "pubdate"))
		if date.IsZero() {
			date = parseDate(feedNodeText(node, "updated"))
		}
		articles = append(articles, Article{Title: title, URL: link, Source: source.Name, FeedURL: source.URL, Published: date, Description: safeDescription(description), Category: articleCategory(title, link, description, false)})
	})
	return dedupeArticles(articles)
}

func feedNodeAttribute(node *htmlparser.Node, element, name string) string {
	var value string
	walkHTML(node, func(child *htmlparser.Node) {
		if value == "" && child.Type == htmlparser.ElementNode && child.Data == element {
			value = attribute(child, name)
		}
	})
	return value
}

func feedNodeText(node *htmlparser.Node, name string) string {
	var result string
	walkHTML(node, func(child *htmlparser.Node) {
		if result == "" && child.Type == htmlparser.ElementNode && child.Data == name {
			result = nodeText(child)
		}
	})
	return result
}

func decodeFeed(payload []byte) (feedDocument, error) {
	var document feedDocument
	if err := xml.NewDecoder(bytes.NewReader(payload)).Decode(&document); err == nil {
		return document, nil
	}
	var tolerant feedDocument
	decoder := xml.NewDecoder(bytes.NewReader(payload))
	decoder.Strict = false
	decoder.Entity = feedEntities
	if err := decoder.Decode(&tolerant); err != nil {
		return feedDocument{}, err
	}
	return tolerant, nil
}

func walkHTML(node *htmlparser.Node, visit func(*htmlparser.Node)) {
	visit(node)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walkHTML(child, visit)
	}
}

func attribute(node *htmlparser.Node, name string) string {
	for _, attr := range node.Attr {
		if attr.Key == name {
			return attr.Val
		}
	}
	return ""
}

func nodeText(node *htmlparser.Node) string {
	if node.Type == htmlparser.TextNode {
		return node.Data
	}
	var text strings.Builder
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		text.WriteString(" ")
		text.WriteString(nodeText(child))
	}
	return text.String()
}

func isVideo(title, url, description string, videoLink bool) bool {
	value := strings.ToLower(title + " " + url + " " + description)
	if strings.Contains(value, "youtube.com") || strings.Contains(value, "youtu.be") || strings.Contains(value, "vimeo.com") || strings.Contains(value, "dailymotion.com") || strings.Contains(value, "twitch.tv") {
		return true
	}
	path := strings.Split(url, "?")[0]
	if strings.HasSuffix(path, ".mp4") || strings.HasSuffix(path, ".webm") || strings.HasSuffix(path, ".mov") || strings.HasSuffix(path, ".m4v") || strings.HasSuffix(path, ".m3u8") {
		return true
	}
	return videoLink
}

func articleCategory(title, url, description string, videoLink bool) ArticleCategory {
	if isVideo(title, url, description, videoLink) {
		return VideoCategory
	}
	return NewsCategory
}

func isJobsFeed(source FeedSource) bool {
	return sourceKind(source.Name, source.URL) == JobSource
}

func sourceKind(name, url string) SourceKind {
	value := strings.ToLower(name + " " + url)
	for _, marker := range []string{"isecjobs", "infosecjobs", "infostud.com/oglasi-za-posao"} {
		if strings.Contains(value, marker) {
			return JobSource
		}
	}
	return RSSSource
}

func clean(value string) string { return strings.Join(strings.Fields(strings.TrimSpace(value)), " ") }
func safeDescription(value string) string {
	if document, err := htmlparser.Parse(strings.NewReader(value)); err == nil {
		value = nodeText(document)
	}
	value = clean(value)
	if len(value) > 240 {
		value = value[:240] + "…"
	}
	return value
}
func parseDate(value string) time.Time {
	for _, layout := range []string{time.RFC3339, time.RFC1123Z, time.RFC1123, time.RFC822, time.RFC822Z, time.RFC3339Nano} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
func relativeTime(t time.Time) string {
	if t.IsZero() {
		return "recently"
	}
	d := time.Since(t)
	if d < time.Minute {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func limitArticles(articles []Article, limit int) []Article {
	if len(articles) > limit {
		return articles[:limit]
	}
	return articles
}

func pageSections(articles []Article) (jobs, newest, videos []Article) {
	for _, article := range articles {
		if article.Category == JobCategory {
			jobs = append(jobs, article)
		} else {
			newest = append(newest, article)
		}
		if article.Category == VideoCategory {
			videos = append(videos, article)
		}
	}
	return limitArticles(jobs, 12), newest, limitArticles(videos, 12)
}

func (a *App) indexHandler(tmpl *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data := a.buildPageData()
		if err := tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
			http.Error(w, err.Error(), 500)
		}
	}
}

func (a *App) buildPageData() PageData {
	a.mu.RLock()
	defer a.mu.RUnlock()
	jobs, newest, videos := pageSections(a.articles)
	health := make([]SourceHealth, 0, a.failed)
	for _, source := range a.health {
		if source.Error != "" {
			health = append(health, source)
		}
	}
	sort.Slice(health, func(i, j int) bool { return health[i].Name < health[j].Name })
	return PageData{
		Articles: a.articles, Jobs: jobs, New: newest, Videos: videos,
		Updated: a.updated, Sources: len(a.sources) + len(a.jobSources), Failed: a.failed,
		SourceNames: sourceNames(a.sources, a.jobSources), RefreshSources: append(append([]FeedSource(nil), a.sources...), a.jobSources...), FailedSources: health, Loading: a.loading,
	}
}

func sourceNames(groups ...[]FeedSource) []string {
	seen := make(map[string]bool)
	var names []string
	for _, group := range groups {
		for _, source := range group {
			if !seen[source.Name] {
				seen[source.Name] = true
				names = append(names, source.Name)
			}
		}
	}
	sort.Strings(names)
	return names
}

func (a *App) refreshHandler(w http.ResponseWriter, r *http.Request) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if sourceURL := r.FormValue("source"); sourceURL != "" {
		go a.refreshSource(ctx, sourceURL)
	} else {
		go a.refresh(ctx)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) healthHandler(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	loading := a.loading
	failed := a.failed
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "loading": loading, "failed": failed})
}

func (a *App) sourcesAPIHandler(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	health := make([]SourceHealth, 0, len(a.health))
	for _, source := range a.health {
		health = append(health, source)
	}
	a.mu.RUnlock()
	sort.Slice(health, func(i, j int) bool { return health[i].Name < health[j].Name })
	writeJSON(w, http.StatusOK, health)
}

func (a *App) articlesAPIHandler(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	articles := append([]Article(nil), a.articles...)
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, articles)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start))
	})
}
