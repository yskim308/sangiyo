package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

const (
	DefaultCompaniesURL = "https://apis.data.go.kr/1300000/jjEopChe/list2/getjjEopChe"
	DefaultJobsURL      = "https://apis.data.go.kr/1300000/CyJeongBo/list"
	DefaultDBPath       = "sangiyo.db"
)

// Config holds runtime configuration loaded from .env and environment variables.
type Config struct {
	CompaniesAPIKey string
	CompaniesURL    string
	JobsAPIKey      string
	JobsURL         string
	DBPath          string
}

// Load reads .env (if present) and constructs a validated Config.
func Load() (Config, error) {
	// Ignore error if .env does not exist; env vars may be supplied by the shell.
	_ = godotenv.Load()

	cfg := Config{
		CompaniesAPIKey: cleanValue(os.Getenv("DATA_GO_KR_COMPANIES_API_KEY")),
		CompaniesURL:    normalizeCompaniesURL(cleanValue(os.Getenv("DATA_GO_KR_COMPANIES_URL"))),
		JobsAPIKey:      cleanValue(os.Getenv("DATA_GO_KR_JOBS_API_KEY")),
		JobsURL:         normalizeJobsURL(cleanValue(os.Getenv("DATA_GO_KR_JOBS_URL"))),
		DBPath:          cleanValue(os.Getenv("SANGIYO_DB_PATH")),
	}

	if cfg.DBPath == "" {
		cfg.DBPath = DefaultDBPath
	}

	return cfg, nil
}

// ValidateCompanies ensures the companies API key and URL are configured.
func (c Config) ValidateCompanies() error {
	if c.CompaniesAPIKey == "" {
		return fmt.Errorf("DATA_GO_KR_COMPANIES_API_KEY is not set in .env or environment")
	}
	if c.CompaniesURL == "" {
		return fmt.Errorf("DATA_GO_KR_COMPANIES_URL is not set in .env or environment")
	}
	return nil
}

func cleanValue(v string) string {
	v = strings.TrimSpace(v)
	// Handle accidental double '=' in .env (e.g. KEY== https://...)
	for strings.HasPrefix(v, "=") {
		v = strings.TrimSpace(strings.TrimPrefix(v, "="))
	}
	return v
}

func normalizeCompaniesURL(u string) string {
	if u == "" {
		return DefaultCompaniesURL
	}
	u = strings.TrimRight(u, "/")
	if strings.HasSuffix(u, "/jjEopChe/list2") {
		return u + "/getjjEopChe"
	}
	return u
}

func normalizeJobsURL(u string) string {
	if u == "" {
		return DefaultJobsURL
	}
	u = strings.TrimRight(u, "/")
	if strings.HasSuffix(u, "/CyJeongBo") {
		return u + "/list"
	}
	return u
}
