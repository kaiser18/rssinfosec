package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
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
	LogFormat             string
	LogLevel              string
	LogFile               string
	LogMaxSizeMB          int
	LogMaxBackups         int
	LogMaxAgeDays         int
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
		LogFormat:             os.Getenv("LOG_FORMAT"),
		LogLevel:              os.Getenv("LOG_LEVEL"),
		LogFile:               os.Getenv("LOG_FILE"),
		LogMaxSizeMB:          50,
		LogMaxBackups:         5,
		LogMaxAgeDays:         30,
	}
	if config.OPMLPath == "" {
		config.OPMLPath = "config/allinfosecnews_sources.opml"
	}
	if config.DBPath == "" {
		config.DBPath = "rssinfosec.db"
	}
	if config.Addr == "" {
		config.Addr = ":8080"
	}
	if config.JobSourcesFile == "" {
		config.JobSourcesFile = "config/job_sources.json"
	}
	if config.LogFile == "" {
		config.LogFile = filepath.Join(filepath.Dir(config.DBPath), "rssinfosec.log")
	}
	if value, err := strconv.Atoi(os.Getenv("LOG_MAX_SIZE_MB")); err == nil && value > 0 {
		config.LogMaxSizeMB = value
	}
	if value, err := strconv.Atoi(os.Getenv("LOG_MAX_BACKUPS")); err == nil && value >= 0 {
		config.LogMaxBackups = value
	}
	if value, err := strconv.Atoi(os.Getenv("LOG_MAX_AGE_DAYS")); err == nil && value > 0 {
		config.LogMaxAgeDays = value
	}
	data, err := os.ReadFile(config.JobSourcesFile)
	if err != nil {
		return Config{}, fmt.Errorf("read job sources: %w", err)
	}
	if err := json.Unmarshal(data, &config.JobSources); err != nil {
		return Config{}, fmt.Errorf("parse job sources: %w", err)
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (c Config) Validate() error {
	if c.FetchWorkers < 1 {
		return fmt.Errorf("FETCH_WORKERS must be greater than zero")
	}
	if c.HTTPTimeout <= 0 || c.SourceRefreshInterval <= 0 {
		return fmt.Errorf("refresh intervals and HTTP timeout must be positive")
	}
	if c.LogMaxSizeMB < 1 || c.LogMaxBackups < 0 || c.LogMaxAgeDays < 1 {
		return fmt.Errorf("log rotation settings are invalid")
	}
	for _, source := range c.JobSources {
		if source.Name == "" || source.Kind != JobSource || source.Provider == "" {
			return fmt.Errorf("invalid job source %q", source.Name)
		}
		parsed, err := url.ParseRequestURI(source.URL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("invalid job source URL for %q", source.Name)
		}
	}
	return nil
}
