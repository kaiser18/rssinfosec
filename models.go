package main

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"sync"
	"time"
)

type FeedSource struct {
	Name     string
	URL      string
	Kind     SourceKind
	Provider string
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
