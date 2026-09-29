package app

import (
	"io"
	"log/slog"
	"os"
	"strings"

	"gopkg.in/natefinch/lumberjack.v2"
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
	file := &lumberjack.Logger{Filename: config.LogFile, MaxSize: config.LogMaxSizeMB, MaxBackups: config.LogMaxBackups, MaxAge: config.LogMaxAgeDays, Compress: true}
	output := io.MultiWriter(file, os.Stderr)
	if strings.EqualFold(config.LogFormat, "json") {
		logger = slog.New(slog.NewJSONHandler(output, options))
	} else {
		logger = slog.New(slog.NewTextHandler(output, options))
	}
	slog.SetDefault(logger)
	return file.Close, nil
}
