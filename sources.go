package main

import (
	"encoding/xml"
	"fmt"
	"os"
	"strings"
)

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
		provider := ""
		if kind == JobSource {
			provider = "foorilla"
		}
		sources = append(sources, FeedSource{Name: name, URL: url, Kind: kind, Provider: provider})
		seen[url] = true
	}
	return sources, nil
}

func (a *App) sourceByURL(rawURL string) (FeedSource, bool) {
	for _, source := range append(append([]FeedSource(nil), a.sources...), a.jobSources...) {
		if source.URL == rawURL {
			return source, true
		}
	}
	return FeedSource{}, false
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
