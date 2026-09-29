package main

import (
	"context"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	config, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	sources, err := loadSources(config.OPMLPath)
	if err != nil {
		log.Fatal(err)
	}
	store, err := OpenStore(config.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	cachedArticles, err := store.LoadArticles()
	if err != nil {
		log.Fatal(err)
	}
	cachedHealth, err := store.LoadHealth()
	if err != nil {
		log.Fatal(err)
	}
	cachedValidators, err := store.LoadValidators()
	if err != nil {
		log.Fatal(err)
	}
	failedSources := 0
	for _, source := range cachedHealth {
		if source.Error != "" {
			failedSources++
		}
	}

	app := &App{
		sources:    sources,
		jobSources: config.JobSources,
		client:     &http.Client{Timeout: config.HTTPTimeout},
		articles:   cachedArticles,
		health:     cachedHealth,
		validators: cachedValidators,
		refreshing: make(map[string]bool),
		store:      store,
		workers:    config.FetchWorkers,
		failed:     failedSources,
	}
	allowedSources := make(map[string]bool, len(sources)+len(app.jobSources))
	for _, source := range append(append([]FeedSource(nil), sources...), app.jobSources...) {
		allowedSources[source.URL] = true
	}
	if err := store.PruneSources(allowedSources); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app.ctx = ctx
	go app.refresh(ctx)
	go app.refreshLoop(ctx, config.SourceRefreshInterval)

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
	mux.HandleFunc("/health", app.healthHandler)
	mux.HandleFunc("/api/sources", app.sourcesAPIHandler)
	mux.HandleFunc("/api/articles", app.articlesAPIHandler)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	server := &http.Server{Addr: config.Addr, Handler: logging(mux)}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("server shutdown: %v", err)
		}
	}()
	log.Printf("rssinfosec listening on http://localhost%s (%d sources)", config.Addr, len(sources))
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
