package main

import (
	"fmt"
	"strings"
	"time"

	htmlparser "golang.org/x/net/html"
)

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

func filterArticles(articles []Article, query, category, source string) []Article {
	query = strings.ToLower(strings.TrimSpace(query))
	category = strings.ToLower(strings.TrimSpace(category))
	var filtered []Article
	for _, article := range articles {
		searchText := strings.ToLower(article.Title + " " + article.Source + " " + article.Description)
		if query != "" && !strings.Contains(searchText, query) {
			continue
		}
		if category != "" && string(article.Category) != category {
			continue
		}
		if source != "" && article.Source != source {
			continue
		}
		filtered = append(filtered, article)
	}
	return filtered
}
