package app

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

// Run initializes the application and serves until it receives a termination signal.
func Run() {
	config, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	closeLogger, err := configureLogger(config)
	if err != nil {
		log.Fatal(err)
	}
	defer closeLogger()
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

	application := &App{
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
	allowedSources := make(map[string]bool, len(sources)+len(application.jobSources))
	for _, source := range append(append([]FeedSource(nil), sources...), application.jobSources...) {
		allowedSources[source.URL] = true
	}
	if err := store.PruneSources(allowedSources); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	application.ctx = ctx
	go application.refresh(ctx)
	go application.refreshLoop(ctx, config.SourceRefreshInterval)

	tmpl := template.Must(template.New("index.html").Funcs(template.FuncMap{
		"relativeTime": relativeTime,
		"formatDate": func(t time.Time) string {
			if t.IsZero() {
				return "Undated"
			}
			return t.Format("02 Jan 2006 · 15:04")
		},
	}).ParseFiles("web/templates/index.html"))
	mux := http.NewServeMux()
	mux.HandleFunc(rootRoute, application.indexHandler(tmpl))
	mux.HandleFunc(refreshRoute, application.refreshHandler)
	mux.HandleFunc(healthRoute, application.healthHandler)
	mux.HandleFunc(sourcesAPIRoute, application.sourcesAPIHandler)
	mux.HandleFunc(articlesAPIRoute, application.articlesAPIHandler)
	mux.Handle(staticRoutePrefix, http.StripPrefix(staticRoutePrefix, http.FileServer(http.Dir("web/static"))))
	server := &http.Server{Addr: config.Addr, Handler: logging(mux)}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("server shutdown failed", "error", err)
		}
	}()
	logger.Info("rssinfosec listening", "address", config.Addr, "sources", len(sources))
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
