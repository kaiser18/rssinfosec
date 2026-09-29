package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	OPMLPath              string
	DBPath                string
	Addr                  string
	FetchWorkers          int
	HTTPTimeout           time.Duration
	SourceRefreshInterval time.Duration
	JobSourcesFile        string
	JobSources            []FeedSource
}

func loadConfig() (Config, error) {
	workers := 16
	if value, err := strconv.Atoi(os.Getenv("FETCH_WORKERS")); err == nil && value > 0 {
		workers = value
	}
	config := Config{
		OPMLPath:              os.Getenv("OPML_FILE"),
		DBPath:                os.Getenv("DB_PATH"),
		Addr:                  os.Getenv("ADDR"),
		FetchWorkers:          workers,
		HTTPTimeout:           12 * time.Second,
		SourceRefreshInterval: 30 * time.Minute,
		JobSourcesFile:        os.Getenv("JOB_SOURCES_FILE"),
	}
	if config.OPMLPath == "" {
		config.OPMLPath = "allinfosecnews_sources.opml"
	}
	if config.DBPath == "" {
		config.DBPath = "rssinfosec.db"
	}
	if config.Addr == "" {
		config.Addr = ":8080"
	}
	if config.JobSourcesFile == "" {
		config.JobSourcesFile = "job_sources.json"
	}
	data, err := os.ReadFile(config.JobSourcesFile)
	if err != nil {
		return Config{}, fmt.Errorf("read job sources: %w", err)
	}
	if err := json.Unmarshal(data, &config.JobSources); err != nil {
		return Config{}, fmt.Errorf("parse job sources: %w", err)
	}
	return config, nil
}
