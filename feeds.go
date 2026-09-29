package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"

	htmlparser "golang.org/x/net/html"
)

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
		articles = append(articles, Article{Title: clean(item.Title), URL: url, Source: source.Name, FeedURL: source.URL, Published: date, Description: safeDescription(text), Category: articleCategory(item.Title, url, text, videoLink)})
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
