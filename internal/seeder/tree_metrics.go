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

// SeedTreeMetrics imports temperature readings from dataloggers_riau.csv
func (s *Seeder) SeedTreeMetrics(ctx context.Context) error {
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

	// Find temperature columns (TempHr1 to TempHr25)
	tempColumns := make([]int, 0, 25)
	for i := 1; i <= 25; i++ {
		colName := fmt.Sprintf("TempHr%d", i)
		idx := findColumnIndex(header, colName)
		if idx != -1 {
			tempColumns = append(tempColumns, idx)
		}
	}

	if len(tempColumns) == 0 {
		return fmt.Errorf("no temperature columns found")
	}

	insertedCount := 0
	skippedCount := 0
	baseTime := time.Now().Add(-48 * time.Hour) // Start 48 hours ago

	// Process each row (each row represents one datalogger location)
	for i, record := range records[1:] {
		if len(record) <= plantationCodeIdx {
			log.Printf("Skipping row %d: insufficient columns", i+2)
			skippedCount++
			continue
		}

		plantationCode := record[plantationCodeIdx]

		// Get trees for this plantation
		var treeIDs []uuid.UUID
		rows, err := s.pool.Query(ctx, `
			SELECT t.id FROM trees t
			JOIN plantations p ON t.plantation_id = p.id
			WHERE p.name = $1
			LIMIT 1
		`, plantationCode)
		if err != nil {
			log.Printf("Warning: Failed to query trees for %s: %v", plantationCode, err)
			skippedCount++
			continue
		}

		for rows.Next() {
			var treeID uuid.UUID
			if err := rows.Scan(&treeID); err != nil {
				log.Printf("Warning: Failed to scan tree ID: %v", err)
				continue
			}
			treeIDs = append(treeIDs, treeID)
		}
		rows.Close()

		if len(treeIDs) == 0 {
			log.Printf("Warning: No trees found for plantation %s", plantationCode)
			skippedCount++
			continue
		}

		treeID := treeIDs[0] // Use first tree

		// Insert metrics for each hour
		for hourIdx, colIdx := range tempColumns {
			if colIdx >= len(record) {
				continue
			}

			tempStr := record[colIdx]
			if tempStr == "" {
				continue
			}

			airTemp, err := strconv.ParseFloat(tempStr, 32)
			if err != nil {
				log.Printf("Warning: Invalid temperature '%s' at row %d, hour %d", tempStr, i+2, hourIdx+1)
				continue
			}

			metric := models.TreeMetric{
				ID:              uuid.New(),
				TreeID:          treeID,
				SoilMoisture:    0.0, // No soil moisture data in dataloggers CSV
				SoilTemperature: 0.0, // No soil temp data
				AirTemperature:  float32(airTemp),
				Timestamp:       baseTime.Add(time.Duration(hourIdx) * time.Hour),
				CreatedAt:       time.Now(),
			}

			query := `
				INSERT INTO tree_metrics (id, tree_id, soil_moisture, soil_temperature, air_temperature, timestamp, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
			`
			_, err = s.pool.Exec(ctx, query,
				metric.ID,
				metric.TreeID,
				metric.SoilMoisture,
				metric.SoilTemperature,
				metric.AirTemperature,
				metric.Timestamp,
				metric.CreatedAt,
			)
			if err != nil {
				log.Printf("Warning: Failed to insert metric: %v", err)
				skippedCount++
				continue
			}

			insertedCount++
		}
	}

	log.Printf("  ✓ Inserted %d tree metrics, skipped %d", insertedCount, skippedCount)
	return nil
}
