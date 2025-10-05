package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/mfaziz/tbsense-csv-migrator/internal/config"
	"github.com/mfaziz/tbsense-csv-migrator/internal/seeder"
)

func main() {
	// Load .env file
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using environment variables")
	}

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Create database connection pool
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Unable to connect to database: %v", err)
	}
	defer pool.Close()

	// Test connection
	if err := pool.Ping(ctx); err != nil {
		log.Fatalf("Unable to ping database: %v", err)
	}
	log.Println("✓ Database connection established")

	// Initialize seeder
	s := seeder.New(pool, cfg.DataDir)

	// Run seeding
	startTime := time.Now()
	log.Println("Starting database seeding...")

	if err := s.SeedAll(ctx); err != nil {
		log.Fatalf("Seeding failed: %v", err)
		os.Exit(1)
	}

	elapsed := time.Since(startTime)
	log.Printf("✓ Database seeding completed successfully in %s", elapsed)
}
