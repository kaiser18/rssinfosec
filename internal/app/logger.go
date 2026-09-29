package app

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

var logger = slog.Default()

func configureLogger(config Config) (func() error, error) {
	level := slog.LevelInfo
	switch strings.ToLower(config.LogLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	options := &slog.HandlerOptions{Level: level}
	file, err := os.OpenFile(config.LogFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return func() error { return nil }, fmt.Errorf("open log file: %w", err)
	}
	output := io.MultiWriter(file, os.Stderr)
	if strings.EqualFold(config.LogFormat, "json") {
		logger = slog.New(slog.NewJSONHandler(output, options))
	} else {
		logger = slog.New(slog.NewTextHandler(output, options))
	}
	slog.SetDefault(logger)
	return file.Close, nil
}
