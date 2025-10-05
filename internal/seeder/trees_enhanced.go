package seeder

import (
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/mfaziz/tbsense-csv-migrator/internal/models"
)

// PlantationInfo holds data for creating trees
type PlantationInfo struct {
	ID          uuid.UUID
	Code        string
	NoPalms     int
	YearsLandOP int
}

// SeedTreesEnhanced creates actual number of trees based on NoPalms from social_riau.csv
func (s *Seeder) SeedTreesEnhanced(ctx context.Context) error {
	log.Println("Seeding trees with actual NoPalms count...")

	// Get valid plantation codes (those with datalogger data)
	validPlantations, err := s.GetValidPlantationCodes()
	if err != nil {
		return fmt.Errorf("failed to get valid plantation codes: %w", err)
	}

	// Read plantation data with NoPalms count
	plantations, err := s.getPlantationInfoWithPalms(ctx)
	if err != nil {
		return fmt.Errorf("failed to get plantation info: %w", err)
	}

	totalTrees := 0
	skippedPlantations := 0
	batchSize := 1000
	var treesBuffer []models.Tree

	// Create trees for each plantation
	for _, pInfo := range plantations {
		// Skip plantations without datalogger data
		if !validPlantations[pInfo.Code] {
			skippedPlantations++
			continue
		}

		if pInfo.NoPalms <= 0 {
			log.Printf("  Warning: Plantation %s has invalid NoPalms=%d, skipping", pInfo.Code, pInfo.NoPalms)
			continue
		}

		// Calculate planted date from YearsLandOP (not used in trees table, but kept for future use)
		_ = time.Now().AddDate(-pInfo.YearsLandOP, 0, 0) // plantedDate

		// Distribute trees across 4 sample points (T1, T2, T3, T4)
		treesPerPoint := pInfo.NoPalms / 4
		remainder := pInfo.NoPalms % 4

		treeCount := 0
		for pointIdx := 1; pointIdx <= 4; pointIdx++ {
			// Sample point name (T1-T4) - stored as metadata in tree_metrics later
			_ = fmt.Sprintf("T%d", pointIdx)
			treesInThisPoint := treesPerPoint
			if pointIdx <= remainder {
				treesInThisPoint++ // Distribute remainder trees
			}

			// Create trees for this sample point
			for treeNum := 1; treeNum <= treesInThisPoint; treeNum++ {
				treeCount++
				tree := models.Tree{
					ID:           uuid.New(),
					PlantationID: pInfo.ID,
					CreatedAt:    time.Now(),
				}

				treesBuffer = append(treesBuffer, tree)

				// Batch insert when buffer is full
				if len(treesBuffer) >= batchSize {
					if err := s.batchInsertTrees(ctx, treesBuffer); err != nil {
						return fmt.Errorf("failed to batch insert trees: %w", err)
					}
					treesBuffer = treesBuffer[:0] // Clear buffer
				}
			}
		}

		totalTrees += treeCount
		log.Printf("  ✓ Created %d trees for plantation %s (NoPalms=%d)", treeCount, pInfo.Code, pInfo.NoPalms)
	}

	// Insert remaining trees
	if len(treesBuffer) > 0 {
		if err := s.batchInsertTrees(ctx, treesBuffer); err != nil {
			return fmt.Errorf("failed to batch insert remaining trees: %w", err)
		}
	}

	log.Printf("Trees seeded successfully: %d total trees from %d plantations", totalTrees, len(plantations)-skippedPlantations)
	return nil
}

// batchInsertTrees inserts multiple trees in a single query
func (s *Seeder) batchInsertTrees(ctx context.Context, trees []models.Tree) error {
	if len(trees) == 0 {
		return nil
	}

	args := make([]interface{}, 0, len(trees)*3)
	valuePlaceholders := make([]string, 0, len(trees))

	for i, t := range trees {
		offset := i * 3
		valuePlaceholders = append(valuePlaceholders, fmt.Sprintf(
			"($%d, $%d, $%d)",
			offset+1, offset+2, offset+3,
		))
		args = append(args, t.ID, t.PlantationID, t.CreatedAt)
	}

	queryBuilder := `INSERT INTO trees (id, plantation_id, created_at) VALUES `
	for i := range valuePlaceholders {
		if i > 0 {
			queryBuilder += ", "
		}
		queryBuilder += valuePlaceholders[i]
	}
	queryBuilder += " ON CONFLICT DO NOTHING"

	_, err := s.pool.Exec(ctx, queryBuilder, args...)
	return err
}

// getPlantationInfoWithPalms reads social_riau.csv and returns plantation data including NoPalms
func (s *Seeder) getPlantationInfoWithPalms(ctx context.Context) ([]PlantationInfo, error) {
	csvPath := filepath.Join(s.dataDir, "social_riau.csv")
	file, err := os.Open(csvPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open social CSV: %w", err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("failed to read social CSV: %w", err)
	}

	if len(records) < 2 {
		return nil, fmt.Errorf("social CSV is empty or missing header")
	}

	// Find column indices
	header := records[0]
	plantationCodeIdx := findColumnIndex(header, "PlantationCode")
	noPalmsIdx := findColumnIndex(header, "NoPalms")
	yearsLandOPIdx := findColumnIndex(header, "YearsLandOP")

	if plantationCodeIdx == -1 || noPalmsIdx == -1 {
		return nil, fmt.Errorf("required columns (PlantationCode, NoPalms) not found in social CSV")
	}

	var result []PlantationInfo

	// Parse data rows
	for i, record := range records[1:] {
		if len(record) <= noPalmsIdx {
			continue
		}

		plantationCode := record[plantationCodeIdx]
		if plantationCode == "" {
			continue
		}

		// Get plantation ID from database
		var plantationID uuid.UUID
		err := s.pool.QueryRow(ctx, "SELECT id FROM plantations WHERE name = $1", plantationCode).Scan(&plantationID)
		if err != nil {
			log.Printf("  Warning: Plantation %s not found in database (row %d), skipping", plantationCode, i+2)
			continue
		}

		// Parse NoPalms
		noPalmsStr := record[noPalmsIdx]
		noPalms, err := strconv.Atoi(noPalmsStr)
		if err != nil {
			log.Printf("  Warning: Invalid NoPalms '%s' for plantation %s (row %d), skipping",
				noPalmsStr, plantationCode, i+2)
			continue
		}

		// Parse YearsLandOP (default to 15 if missing or invalid)
		yearsLandOP := 15
		if yearsLandOPIdx != -1 && len(record) > yearsLandOPIdx {
			if years, err := strconv.Atoi(record[yearsLandOPIdx]); err == nil && years > 0 {
				yearsLandOP = years
			}
		}

		result = append(result, PlantationInfo{
			ID:          plantationID,
			Code:        plantationCode,
			NoPalms:     noPalms,
			YearsLandOP: yearsLandOP,
		})
	}

	return result, nil
}
