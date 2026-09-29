package main

import (
	"context"
	"fmt"
	"net/http"
	neturl "net/url"
	"strings"
	"time"

	htmlparser "golang.org/x/net/html"
)

type jobParser interface {
	Parse(*htmlparser.Node, FeedSource, string) []Article
}

type foorillaJobParser struct{}
type infostudJobParser struct{}

func (a *App) fetchJobs(ctx context.Context, source FeedSource) ([]Article, error) {
	endpoint := source.URL
	parser := jobParser(infostudJobParser{})
	if strings.Contains(strings.ToLower(source.URL), "isecjobs") || strings.Contains(strings.ToLower(source.Name), "isecjobs") {
		endpoint = "https://foorilla.com/hiring/jobs/"
		parser = foorillaJobParser{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rssinfosec/1.0 (+https://localhost)")
	if _, ok := parser.(foorillaJobParser); ok {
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
		return nil, sourceHTTPError{status: response.StatusCode, err: fmt.Errorf("%s returned HTTP %d", endpoint, response.StatusCode)}
	}
	document, err := htmlparser.Parse(response.Body)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", endpoint, err)
	}
	return parser.Parse(document, source, endpoint), nil
}

func (foorillaJobParser) Parse(document *htmlparser.Node, source FeedSource, endpoint string) []Article {
	return parseJobLinks(document, source, endpoint, func(node *htmlparser.Node, href string) (string, bool) {
		if attribute(node, "data-action-id") != "hiring.job.open" {
			return "", false
		}
		return attribute(node, "hx-get"), true
	})
}

func (infostudJobParser) Parse(document *htmlparser.Node, source FeedSource, endpoint string) []Article {
	return parseJobLinks(document, source, endpoint, func(_ *htmlparser.Node, href string) (string, bool) {
		if !isExternalJobLink(endpoint, href) {
			return "", false
		}
		return href, true
	})
}

func parseJobHTML(document *htmlparser.Node, source FeedSource, endpoint string) []Article {
	if strings.Contains(endpoint, "foorilla.com") {
		return foorillaJobParser{}.Parse(document, source, endpoint)
	}
	return infostudJobParser{}.Parse(document, source, endpoint)
}

func isExternalJobLink(endpoint, href string) bool {
	value := strings.ToLower(endpoint + " " + href)
	if strings.Contains(value, "infostud.com") {
		return strings.Contains(value, "/posao/")
	}
	return false
}

func parseJobLinks(document *htmlparser.Node, source FeedSource, endpoint string, linkFor func(*htmlparser.Node, string) (string, bool)) []Article {
	baseURL, _ := neturl.Parse(endpoint)
	var articles []Article
	seen := make(map[string]bool)
	walkHTML(document, func(node *htmlparser.Node) {
		if node.Type != htmlparser.ElementNode || node.Data != "a" {
			return
		}
		href, ok := linkFor(node, attribute(node, "href"))
		if !ok {
			return
		}
		link, err := baseURL.Parse(href)
		if err != nil || link.Path == "" || seen[link.String()] {
			return
		}
		title := strings.TrimSpace(strings.TrimPrefix(clean(nodeText(node)), "Featured"))
		if title == "" {
			return
		}
		seen[link.String()] = true
		articles = append(articles, Article{
			Title: title, URL: link.String(), Source: source.Name, FeedURL: source.URL, Published: time.Now(),
			Description: safeDescription("Job advertisement from " + source.Name), Category: JobCategory,
		})
	})
	return articles
}
