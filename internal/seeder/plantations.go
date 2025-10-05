package seeder

import (
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mfaziz/tbsense-csv-migrator/internal/models"
)

// SeedPlantations imports plantation data from social_riau.csv
func (s *Seeder) SeedPlantations(ctx context.Context) error {
	// Get valid plantation codes (those with datalogger data)
	validPlantations, err := s.GetValidPlantationCodes()
	if err != nil {
		return fmt.Errorf("failed to get valid plantation codes: %w", err)
	}
	log.Printf("  Found %d plantations with datalogger data", len(validPlantations))

	filePath := filepath.Join(s.dataDir, "social_riau.csv")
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

	// Parse header to find column indices
	header := records[0]
	plantationCodeIdx := findColumnIndex(header, "PlantationCode")
	plantationAreaIdx := findColumnIndex(header, "PlantationArea")

	if plantationCodeIdx == -1 || plantationAreaIdx == -1 {
		return fmt.Errorf("required columns not found in CSV")
	}

	// Track inserted plantations
	insertedCount := 0
	skippedCount := 0
	noDataCount := 0

	// Collect valid plantations for batch insert
	var plantationsToInsert []models.Plantation

	// Process each row
	for i, record := range records[1:] {
		if len(record) <= plantationAreaIdx {
			log.Printf("Skipping row %d: insufficient columns", i+2)
			skippedCount++
			continue
		}

		plantationCode := record[plantationCodeIdx]
		if plantationCode == "" {
			log.Printf("Skipping row %d: empty plantation code", i+2)
			skippedCount++
			continue
		}

		// Skip plantations without datalogger data
		if !validPlantations[plantationCode] {
			noDataCount++
			continue
		}

		// Parse area
		areaStr := record[plantationAreaIdx]
		area, err := strconv.ParseFloat(areaStr, 32)
		if err != nil || area <= 0 {
			log.Printf("Skipping row %d: invalid area '%s'", i+2, areaStr)
			skippedCount++
			continue
		}

		// Create plantation model
		plantation := models.Plantation{
			ID:               uuid.New(),
			Name:             plantationCode,
			LandAreaHectares: float32(area),
			PlantedDate:      time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), // Default date
			CreatedAt:        time.Now(),
		}

		plantationsToInsert = append(plantationsToInsert, plantation)
	}

	// Batch insert all plantations
	if len(plantationsToInsert) > 0 {
		err = s.batchInsertPlantations(ctx, plantationsToInsert)
		if err != nil {
			return fmt.Errorf("failed to batch insert plantations: %w", err)
		}
		insertedCount = len(plantationsToInsert)
	}

	log.Printf("  ✓ Inserted %d plantations, skipped %d (no datalogger data: %d, other: %d)",
		insertedCount, noDataCount+skippedCount, noDataCount, skippedCount)
	return nil
}

// batchInsertPlantations inserts multiple plantations in a single query
func (s *Seeder) batchInsertPlantations(ctx context.Context, plantations []models.Plantation) error {
	if len(plantations) == 0 {
		return nil
	}

	args := make([]interface{}, 0, len(plantations)*5)
	valuePlaceholders := make([]string, 0, len(plantations))

	for i, p := range plantations {
		offset := i * 5
		valuePlaceholders = append(valuePlaceholders, fmt.Sprintf(
			"($%d, $%d, $%d, $%d, $%d)",
			offset+1, offset+2, offset+3, offset+4, offset+5,
		))
		args = append(args, p.ID, p.Name, p.LandAreaHectares, p.PlantedDate, p.CreatedAt)
	}

	queryBuilder := `INSERT INTO plantations (id, name, land_area_hectares, planted_date, created_at) VALUES `
	for i := range valuePlaceholders {
		if i > 0 {
			queryBuilder += ", "
		}
		queryBuilder += valuePlaceholders[i]
	}
	queryBuilder += " ON CONFLICT (name) DO NOTHING"

	_, err := s.pool.Exec(ctx, queryBuilder, args...)
	return err
}

// findColumnIndex finds the index of a column by name (case-insensitive)
func findColumnIndex(header []string, columnName string) int {
	for i, col := range header {
		// Trim spaces and BOM characters
		cleanCol := strings.TrimSpace(strings.Trim(col, "\ufeff"))
		if cleanCol == columnName {
			return i
		}
	}
	return -1
}
