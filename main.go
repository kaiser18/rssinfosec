package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"html/template"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"sort"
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

type Article struct {
	Title       string
	URL         string
	Source      string
	Published   time.Time
	Description string
	IsVideo     bool
	IsJob       bool
}

type PageData struct {
	Articles []Article
	Jobs     []Article
	New      []Article
	Videos   []Article
	Updated  time.Time
	Sources  int
	Failed   int
	Loading  bool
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
}

type fetchResult struct {
	articles []Article
	err      error
}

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

	app := &App{
		sources: sources,
		jobSources: []FeedSource{
			{Name: "Infostud · IT jobs", URL: "https://poslovi.infostud.com/oglasi-za-posao/it", Kind: JobSource},
		},
		client: &http.Client{Timeout: 12 * time.Second},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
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
		if url == "" || seen[url] {
			continue
		}
		name := strings.TrimSpace(outline.Title)
		if name == "" {
			name = strings.TrimSpace(outline.Text)
		}
		kind := RSSSource
		if isJobsFeed(FeedSource{Name: name, URL: url}) {
			kind = JobSource
		}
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

	jobs := make(chan FeedSource)
	results := make(chan fetchResult)
	feedSources := append(append([]FeedSource(nil), a.sources...), a.jobSources...)
	var workers sync.WaitGroup
	for i := 0; i < 16; i++ {
		workers.Go(func() {
			for source := range jobs {
				articles, err := a.fetchFeed(ctx, source)
				results <- fetchResult{articles: articles, err: err}
			}
		})
	}
	go func() {
		for _, source := range feedSources {
			jobs <- source
		}
		close(jobs)
		workers.Wait()
		close(results)
	}()
	var all []Article
	failed := 0
	for result := range results {
		if result.err != nil {
			failed++
			continue
		}
		all = append(all, result.articles...)
		sort.SliceStable(all, func(i, j int) bool { return all[i].Published.After(all[j].Published) })
		if len(all) > 150 {
			all = all[:150]
		}
		a.mu.Lock()
		a.articles = append([]Article(nil), all...)
		a.failed = failed
		a.updated = time.Now()
		a.mu.Unlock()
	}
	a.mu.Lock()
	a.failed = failed
	a.updated = time.Now()
	a.mu.Unlock()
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
	response, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("%s returned HTTP %d", source.URL, response.StatusCode)
	}
	var document feedDocument
	if err := xml.NewDecoder(response.Body).Decode(&document); err != nil {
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
			Title: clean(item.Title), URL: url, Source: source.Name, Published: date,
			Description: safeDescription(text), IsVideo: isVideo(item.Title, url, text, videoLink),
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
		articles = append(articles, Article{Title: clean(entry.Title), URL: url, Source: source.Name, Published: parseDate(entry.Updated), Description: safeDescription(text), IsVideo: isVideo(entry.Title, url, text, videoLink)})
	}
	return articles, nil
}

func (a *App) fetchJobs(ctx context.Context, source FeedSource) ([]Article, error) {
	endpoint := source.URL
	if strings.Contains(strings.ToLower(source.URL), "isecjobs") || strings.Contains(strings.ToLower(source.Name), "isecjobs") {
		endpoint = "https://foorilla.com/hiring/jobs/"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rssinfosec/1.0 (+https://localhost)")
	if strings.Contains(endpoint, "foorilla.com") {
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Referer", "https://foorilla.com/hiring/")
	}
	response, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("%s returned HTTP %d", endpoint, response.StatusCode)
	}
	document, err := htmlparser.Parse(response.Body)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", endpoint, err)
	}
	return parseJobHTML(document, source, endpoint), nil
}

func parseJobHTML(document *htmlparser.Node, source FeedSource, endpoint string) []Article {
	baseURL, _ := neturl.Parse(endpoint)
	var articles []Article
	seen := make(map[string]bool)
	walkHTML(document, func(node *htmlparser.Node) {
		if node.Type != htmlparser.ElementNode || node.Data != "a" {
			return
		}
		href := attribute(node, "href")
		if strings.Contains(endpoint, "foorilla.com") && attribute(node, "data-action-id") == "hiring.job.open" {
			href = attribute(node, "hx-get")
		} else if !isExternalJobLink(endpoint, href) {
			return
		}
		link, err := baseURL.Parse(href)
		if err != nil || link.Path == "" {
			return
		}
		if seen[link.String()] {
			return
		}
		title := strings.TrimSpace(strings.TrimPrefix(clean(nodeText(node)), "Featured"))
		if title == "" {
			return
		}
		seen[link.String()] = true
		articles = append(articles, Article{
			Title: title, URL: link.String(), Source: source.Name, Published: time.Now(),
			Description: safeDescription("Job advertisement from " + source.Name), IsJob: true,
		})
	})
	return articles
}

func isExternalJobLink(endpoint, href string) bool {
	value := strings.ToLower(endpoint + " " + href)
	if strings.Contains(value, "infostud.com") {
		return strings.Contains(value, "/posao/")
	}
	return false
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

func isJobsFeed(source FeedSource) bool {
	value := strings.ToLower(source.Name + " " + source.URL)
	return strings.Contains(value, "isecjobs") || strings.Contains(value, "infosecjobs") || strings.Contains(value, "infostud.com/oglasi-za-posao")
}

func clean(value string) string { return strings.Join(strings.Fields(strings.TrimSpace(value)), " ") }
func safeDescription(value string) string {
	value = strings.TrimSpace(value)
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
		if article.IsJob {
			jobs = append(jobs, article)
		} else {
			newest = append(newest, article)
		}
		if article.IsVideo {
			videos = append(videos, article)
		}
	}
	return limitArticles(jobs, 12), newest, limitArticles(videos, 12)
}

func (a *App) indexHandler(tmpl *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		jobs, newest, videos := pageSections(a.articles)
		data := PageData{Articles: a.articles, Jobs: jobs, New: newest, Videos: videos, Updated: a.updated, Sources: len(a.sources) + len(a.jobSources), Failed: a.failed, Loading: a.loading}
		a.mu.RUnlock()
		if err := tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
			http.Error(w, err.Error(), 500)
		}
	}
}
func (a *App) refreshHandler(w http.ResponseWriter, r *http.Request) {
	go a.refresh(context.Background())
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start))
	})
}
