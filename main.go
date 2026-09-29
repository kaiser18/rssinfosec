package main

import (
	"context"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	path := os.Getenv("OPML_FILE")
	if path == "" {
		path = "allinfosecnews_sources.opml"
	}
	sources, err := loadSources(path)
	if err != nil {
		log.Fatal(err)
	}
	databasePath := os.Getenv("DB_PATH")
	if databasePath == "" {
		databasePath = "rssinfosec.db"
	}
	store, err := OpenStore(databasePath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	workerCount := 16
	if configuredWorkers, parseErr := strconv.Atoi(os.Getenv("FETCH_WORKERS")); parseErr == nil && configuredWorkers > 0 {
		workerCount = configuredWorkers
	}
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
		sources: sources,
		jobSources: []FeedSource{
			{Name: "Infostud · IT jobs", URL: "https://poslovi.infostud.com/oglasi-za-posao/it", Kind: JobSource},
		},
		client:     &http.Client{Timeout: 12 * time.Second},
		articles:   cachedArticles,
		health:     cachedHealth,
		validators: cachedValidators,
		refreshing: make(map[string]bool),
		store:      store,
		workers:    workerCount,
		failed:     failedSources,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app.ctx = ctx
	go app.refresh(ctx)
	go app.refreshLoop(ctx, 30*time.Minute)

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
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{Addr: addr, Handler: logging(mux)}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("server shutdown: %v", err)
		}
	}()
	log.Printf("rssinfosec listening on http://localhost%s (%d sources)", addr, len(sources))
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
