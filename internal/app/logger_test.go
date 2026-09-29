package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigureLoggerWritesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rssinfosec.log")
	closeLogger, err := configureLogger(Config{LogFile: path, LogFormat: "json", LogLevel: "info", LogMaxSizeMB: 1, LogMaxBackups: 1, LogMaxAgeDays: 1})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("logger test")
	if err := closeLogger(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("logger file is empty")
	}
}
