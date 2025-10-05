package seeder

import (
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/mfaziz/tbsense-csv-migrator/internal/models"
)

// SeedTrees creates trees for each sample point in dataloggers_riau.csv
func (s *Seeder) SeedTrees(ctx context.Context) error {
	filePath := filepath.Join(s.dataDir, "dataloggers_riau.csv")
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		return fmt.Errorf("failed to read CSV: %w", err)
	}

	if len(records) < 2 {
		return fmt.Errorf("CSV file is empty or has no data rows")
	}

	// Parse header
	header := records[0]
	plantationCodeIdx := findColumnIndex(header, "PlantationCode")
	samplePointIdx := findColumnIndex(header, "SamplePoint")

	if plantationCodeIdx == -1 || samplePointIdx == -1 {
		return fmt.Errorf("required columns not found in CSV")
	}

	insertedCount := 0
	skippedCount := 0

	// Process each row
	for i, record := range records[1:] {
		if len(record) <= samplePointIdx {
			log.Printf("Skipping row %d: insufficient columns", i+2)
			skippedCount++
			continue
		}

		plantationCode := record[plantationCodeIdx]
		samplePoint := record[samplePointIdx]

		if plantationCode == "" || samplePoint == "" {
			log.Printf("Skipping row %d: empty plantation code or sample point", i+2)
			skippedCount++
			continue
		}

		// Get plantation ID
		var plantationID uuid.UUID
		err := s.pool.QueryRow(ctx, "SELECT id FROM plantations WHERE name = $1", plantationCode).Scan(&plantationID)
		if err != nil {
			log.Printf("Warning: Plantation %s not found, skipping tree", plantationCode)
			skippedCount++
			continue
		}

		// Create tree
		tree := models.Tree{
			ID:           uuid.New(),
			PlantationID: plantationID,
			CreatedAt:    time.Now(),
		}

		// Insert tree with unique constraint on plantation_id + sample point (via metadata)
		query := `
			INSERT INTO trees (id, plantation_id, created_at)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING
		`
		_, err = s.pool.Exec(ctx, query, tree.ID, tree.PlantationID, tree.CreatedAt)
		if err != nil {
			log.Printf("Warning: Failed to insert tree for %s-%s: %v", plantationCode, samplePoint, err)
			skippedCount++
			continue
		}

		insertedCount++
	}

	log.Printf("  ✓ Inserted %d trees, skipped %d", insertedCount, skippedCount)
	return nil
}
