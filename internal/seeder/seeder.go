package seeder

import (
	"context"
	"fmt"
	"log"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Seeder struct {
	pool    *pgxpool.Pool
	dataDir string
}

func New(pool *pgxpool.Pool, dataDir string) *Seeder {
	return &Seeder{
		pool:    pool,
		dataDir: dataDir,
	}
}

// SeedAll runs all seeding operations in the correct order
func (s *Seeder) SeedAll(ctx context.Context) error {
	// 1. Seed plantations from social_riau.csv and environmental_riau.csv
	log.Println("→ Seeding plantations...")
	if err := s.SeedPlantations(ctx); err != nil {
		return fmt.Errorf("failed to seed plantations: %w", err)
	}

	// 2. Seed trees with actual NoPalms count from social_riau.csv
	log.Println("→ Seeding trees (enhanced)...")
	if err := s.SeedTreesEnhanced(ctx); err != nil {
		return fmt.Errorf("failed to seed trees: %w", err)
	}

	// 3. Seed tree metrics with soil data for all trees
	log.Println("→ Seeding tree metrics (enhanced)...")
	if err := s.SeedTreeMetricsEnhanced(ctx); err != nil {
		return fmt.Errorf("failed to seed tree metrics: %w", err)
	}

	// 4. Seed plantation harvests based on yield data
	log.Println("→ Seeding harvests...")
	if err := s.SeedHarvests(ctx); err != nil {
		return fmt.Errorf("failed to seed harvests: %w", err)
	}

	return nil
}
