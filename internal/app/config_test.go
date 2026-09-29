package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	directory := t.TempDir()
	jobFile := filepath.Join(directory, "jobs.json")
	if err := os.WriteFile(jobFile, []byte(`[{
		"name":"Test jobs",
		"url":"https://example.test/jobs",
		"kind":"jobs",
		"provider":"test"
	}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPML_FILE", filepath.Join(directory, "sources.opml"))
	t.Setenv("DB_PATH", filepath.Join(directory, "app.db"))
	t.Setenv("ADDR", ":9999")
	t.Setenv("FETCH_WORKERS", "3")
	t.Setenv("JOB_SOURCES_FILE", jobFile)
	t.Setenv("LOG_MAX_SIZE_MB", "10")
	config, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.FetchWorkers != 3 || config.Addr != ":9999" || len(config.JobSources) != 1 || config.LogMaxSizeMB != 10 {
		t.Fatalf("unexpected config: %#v", config)
	}
}

func TestConfigRejectsInvalidJobSource(t *testing.T) {
	config := Config{FetchWorkers: 1, HTTPTimeout: 1, SourceRefreshInterval: 1, LogMaxSizeMB: 1, LogMaxAgeDays: 1, JobSources: []FeedSource{{Name: "broken", Kind: JobSource, Provider: "test", URL: "not-a-url"}}}
	if err := config.Validate(); err == nil {
		t.Fatal("expected invalid job source to be rejected")
	}
}
