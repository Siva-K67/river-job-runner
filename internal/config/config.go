// Package config reads the server settings from the environment.
package config

import (
	"fmt"
	"strconv"
	"time"
)

// Config holds every setting the server needs.
type Config struct {
	Addr        string // HTTP listen address
	DatabaseURL string // Postgres connection string
	OpenAPIPath string // the OpenAPI spec file that requests are checked against

	RiverMaxWorkers int           // how many jobs River runs at once
	RiverJobTimeout time.Duration // a job running longer than this is cancelled
	TestTimeout     time.Duration // one test running longer than this is aborted
}

// Load reads the config through getenv, so tests can pass their own values.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:            orDefault(getenv("HTTP_ADDR"), ":8080"),
		DatabaseURL:     orDefault(getenv("DATABASE_URL"), "postgres://postgres:river@localhost:5434/river"),
		OpenAPIPath:     orDefault(getenv("OPENAPI_PATH"), "openapi.yaml"),
		RiverMaxWorkers: 5,
		RiverJobTimeout: 5 * time.Minute,
		TestTimeout:     30 * time.Second,
	}
	if v := getenv("RIVER_MAX_WORKERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("RIVER_MAX_WORKERS must be a positive number, got %q", v)
		}
		cfg.RiverMaxWorkers = n
	}
	if v := getenv("RIVER_JOB_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("RIVER_JOB_TIMEOUT must be a duration like 60s, got %q", v)
		}
		cfg.RiverJobTimeout = d
	}
	if v := getenv("TEST_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("TEST_TIMEOUT must be a duration like 30s, got %q", v)
		}
		cfg.TestTimeout = d
	}
	return cfg, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
