package app

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"sort"
	"time"
)

const (
	rootRoute         = "/"
	refreshRoute      = "/refresh"
	healthRoute       = "/health"
	sourcesAPIRoute   = "/api/sources"
	articlesAPIRoute  = "/api/articles"
	staticRoutePrefix = "/static/"
)

func (a *App) indexHandler(tmpl *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data := a.buildPageData()
		if err := tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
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
		SourceNames:    sourceNames(a.sources, a.jobSources),
		RefreshSources: append(append([]FeedSource(nil), a.sources...), a.jobSources...),
		FailedSources:  health, Loading: a.loading,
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
	writeJSON(w, http.StatusOK, filterArticles(articles, r.URL.Query().Get("q"), r.URL.Query().Get("category"), r.URL.Query().Get("source")))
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
		logger.Info("http request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
	})
}
