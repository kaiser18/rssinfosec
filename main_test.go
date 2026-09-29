package main

import (
	"strings"
	"testing"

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
		{Title: "Job ad", IsJob: true},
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
