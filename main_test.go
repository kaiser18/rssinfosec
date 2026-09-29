package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	htmlparser "golang.org/x/net/html"
)

func TestIsVideo(t *testing.T) {
	tests := []struct {
		name        string
		title       string
		url         string
		description string
		media       bool
		want        bool
	}{
		{name: "youtube url", url: "https://www.youtube.com/watch?v=abc", want: true},
		{name: "video enclosure", media: true, want: true},
		{name: "ordinary article mentioning video", title: "Security video analysis", description: "The article discusses a video shared online.", want: false},
		{name: "video file", url: "https://example.test/archive.webm?download=1", want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isVideo(test.title, test.url, test.description, test.media); got != test.want {
				t.Fatalf("isVideo() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestIsJobsFeed(t *testing.T) {
	if !isJobsFeed(FeedSource{Name: "isecjobs.com", URL: "https://isecjobs.com/feed/"}) {
		t.Fatal("isJobsFeed() did not recognize the OPML jobs source")
	}
	if sourceKind("Security News", "https://example.test/feed") != RSSSource {
		t.Fatal("sourceKind() misclassified an RSS feed")
	}
}

func TestInfostudJobLinksExcludeNavigation(t *testing.T) {
	endpoint := "https://poslovi.infostud.com/oglasi-za-posao/it"
	if isExternalJobLink(endpoint, "/oglasi-za-posao/it?page=2") {
		t.Fatal("search navigation should not be treated as a job ad")
	}
	if !isExternalJobLink(endpoint, "/posao/software-engineer/example-company/123456") {
		t.Fatal("job detail link should be treated as a job ad")
	}
}

func TestParseJobHTML(t *testing.T) {
	document, err := htmlparser.Parse(strings.NewReader(`
		<a href="/oglasi-za-posao/it?page=2">Next page</a>
		<a href="/posao/software-engineer/acme/123">Software Engineer</a>
	`))
	if err != nil {
		t.Fatal(err)
	}
	articles := parseJobHTML(document, FeedSource{Name: "Infostud · IT jobs"}, "https://poslovi.infostud.com/oglasi-za-posao/it")
	if len(articles) != 1 || articles[0].Title != "Software Engineer" {
		t.Fatalf("parsed jobs = %#v, want one job detail", articles)
	}
}

func TestPageSectionsExcludeJobsFromNew(t *testing.T) {
	articles := []Article{
		{Title: "Job ad", Category: JobCategory},
		{Title: "Security news"},
	}
	jobs, newest, _ := pageSections(articles)
	if len(jobs) != 1 || jobs[0].Title != "Job ad" {
		t.Fatalf("jobs = %#v, want the job ad", jobs)
	}
	if len(newest) != 1 || newest[0].Title != "Security news" {
		t.Fatalf("newest = %#v, want only non-job stories", newest)
	}
}

func TestDedupeArticles(t *testing.T) {
	articles := dedupeArticles([]Article{
		{Title: "First", URL: "https://example.test/story?utm_source=feed"},
		{Title: "Duplicate", URL: "https://example.test/story"},
		{Title: "Other", URL: "https://example.test/other"},
	})
	if len(articles) != 2 {
		t.Fatalf("dedupeArticles() returned %d articles, want 2", len(articles))
	}
}

func TestRemoveSourceArticles(t *testing.T) {
	remaining := removeSourceArticles([]Article{
		{Title: "Keep", Source: "Other", FeedURL: "https://other.test/feed"},
		{Title: "Remove", Source: "Target", FeedURL: "https://target.test/feed"},
	}, FeedSource{Name: "Target", URL: "https://target.test/feed"})
	if len(remaining) != 1 || remaining[0].Title != "Keep" {
		t.Fatalf("removeSourceArticles() = %#v, want only the unrelated article", remaining)
	}
}

func TestFilterArticles(t *testing.T) {
	articles := []Article{
		{Title: "Cloud security report", Source: "Example", Description: "Research", Category: NewsCategory},
		{Title: "Security hiring", Source: "Jobs", Description: "Engineer role", Category: JobCategory},
	}
	filtered := filterArticles(articles, "cloud", "news", "Example")
	if len(filtered) != 1 || filtered[0].Title != "Cloud security report" {
		t.Fatalf("filterArticles() = %#v, want the matching article", filtered)
	}
}

func TestAPIHandlers(t *testing.T) {
	app := &App{articles: []Article{{Title: "Security story", Category: NewsCategory}}, health: map[string]SourceHealth{}}
	request := httptest.NewRequest("GET", "/health", nil)
	response := httptest.NewRecorder()
	app.healthHandler(response, request)
	if response.Code != 200 {
		t.Fatalf("health status = %d, want 200", response.Code)
	}
	request = httptest.NewRequest("GET", "/api/articles?q=security", nil)
	response = httptest.NewRecorder()
	app.articlesAPIHandler(response, request)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "Security story") {
		t.Fatalf("articles API response = %d %s", response.Code, response.Body.String())
	}
}

func TestDecodeFeedToleratesCommonEntities(t *testing.T) {
	document, err := decodeFeed([]byte(`<rss><channel><item><title>Security &nbsp; Brief &#8211; Today</title><link>https://example.test/story</link></item></channel></rss>`))
	if err != nil {
		t.Fatalf("decodeFeed() error = %v", err)
	}
	if len(document.Items) != 1 || document.Items[0].Title == "" {
		t.Fatalf("decodeFeed() returned %#v, want one titled item", document.Items)
	}
}

func TestParseMalformedFeedRecoversItems(t *testing.T) {
	articles := parseMalformedFeed([]byte(`<rss><channel><item><title>Recovered story</title><link>https://example.test/recovered</link><description>Preview</description>`), FeedSource{Name: "Broken feed"})
	if len(articles) != 1 || articles[0].Title != "Recovered story" {
		t.Fatalf("parseMalformedFeed() = %#v, want one recovered item", articles)
	}
}

func TestParseMalformedFeedRecoversAtomEntries(t *testing.T) {
	articles := parseMalformedFeed([]byte(`<feed><entry><title>Recovered Atom story</title><link href="https://example.test/atom"/><updated>2026-09-29T12:00:00Z</updated></entry></feed>`), FeedSource{Name: "Broken Atom feed"})
	if len(articles) != 1 || articles[0].Title != "Recovered Atom story" {
		t.Fatalf("parseMalformedFeed() = %#v, want one recovered Atom entry", articles)
	}
}

func TestLooksLikeHTML(t *testing.T) {
	if !looksLikeHTML([]byte("\xef\xbb\xbf <!doctype html><html></html>")) {
		t.Fatal("looksLikeHTML() failed to identify an HTML response")
	}
	if looksLikeHTML([]byte("<rss><channel></channel></rss>")) {
		t.Fatal("looksLikeHTML() misidentified an RSS response")
	}
}

func TestDecodeFeedRejectsEmptyResponse(t *testing.T) {
	if _, err := decodeFeed([]byte{}); err == nil {
		t.Fatal("decodeFeed() accepted an empty response")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	want := []Article{{Title: "Persisted story", URL: "https://example.test/story", Source: "Example", FeedURL: "https://example.test/feed", Category: NewsCategory}}
	if err := store.ReplaceArticles(want); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadArticles()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != want[0].Title {
		t.Fatalf("loaded articles = %#v, want %#v", got, want)
	}
	health := map[string]SourceHealth{"https://example.test/feed": {Name: "Example", URL: "https://example.test/feed", Checked: time.Now(), Error: "unavailable"}}
	if err := store.ReplaceHealth(health); err != nil {
		t.Fatal(err)
	}
	loadedHealth, err := store.LoadHealth()
	if err != nil {
		t.Fatal(err)
	}
	if !loadedHealth["https://example.test/feed"].LastSuccess.IsZero() {
		t.Fatal("missing last success should remain a zero timestamp")
	}
}
