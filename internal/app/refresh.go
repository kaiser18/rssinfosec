package app

import (
	"context"
	"errors"
	neturl "net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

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
		logger.Error("persist articles failed", "error", err)
	}
	if err := a.store.ReplaceHealth(health); err != nil {
		logger.Error("persist source health failed", "error", err)
	}
	if err := a.store.ReplaceValidators(validators); err != nil {
		logger.Error("persist HTTP validators failed", "error", err)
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
