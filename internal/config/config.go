package config

import (
	"fmt"
	"os"
)

type Config struct {
	DatabaseURL string
	DataDir     string
}

func Load() (*Config, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return nil, fmt.Errorf("DATABASE_URL environment variable is required")
	}

	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "seeder-data" // default
	}

	return &Config{
		DatabaseURL: dbURL,
		DataDir:     dataDir,
	}, nil
}
