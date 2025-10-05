package seeder

import (
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/mfaziz/tbsense-csv-migrator/internal/models"
)

// HarvestInfo holds harvest data for generating records
type HarvestInfo struct {
	PlantationID              uuid.UUID
	PlantationCode            string
	NoOPHarvestsMonthly       int
	AmountOPYieldMonthly      float64
	AmountOPYieldPerHAMonthly float64
}

// SeedHarvests generates artificial but realistic harvest records based on social_riau.csv
func (s *Seeder) SeedHarvests(ctx context.Context) error {
	log.Println("Seeding plantation harvests...")

	// Read harvest data from social_riau.csv
	harvestInfos, err := s.getHarvestInfo(ctx)
	if err != nil {
		return fmt.Errorf("failed to get harvest info: %w", err)
	}

	// Generate 12 months of harvest history
	totalHarvests := 0
	monthsBack := 12
	now := time.Now()
	batchSize := 500
	var harvestsBuffer []models.PlantationHarvest

	for _, hInfo := range harvestInfos {
		if hInfo.NoOPHarvestsMonthly <= 0 || hInfo.AmountOPYieldMonthly <= 0 {
			log.Printf("  Warning: Plantation %s has invalid harvest data, skipping", hInfo.PlantationCode)
			continue
		}

		// Calculate yield per harvest (with some variation)
		baseYieldPerHarvest := hInfo.AmountOPYieldMonthly / float64(hInfo.NoOPHarvestsMonthly)

		plantationHarvests := 0

		// Generate harvests for past N months
		for monthOffset := 0; monthOffset < monthsBack; monthOffset++ {
			// Calculate month start date
			monthDate := now.AddDate(0, -monthOffset, 0)
			monthStart := time.Date(monthDate.Year(), monthDate.Month(), 1, 0, 0, 0, 0, time.Local)

			// Apply seasonal variation (±15%)
			// Higher yields in June-August (rainy season end), lower in Dec-Feb
			seasonalFactor := 1.0
			month := monthDate.Month()
			if month >= 6 && month <= 8 {
				seasonalFactor = 1.15 // +15% in mid-year
			} else if month >= 12 || month <= 2 {
				seasonalFactor = 0.85 // -15% in early year
			}

			// Generate N harvests for this month
			for harvestNum := 0; harvestNum < hInfo.NoOPHarvestsMonthly; harvestNum++ {
				// Skip some harvests randomly (5% chance to simulate real-world issues)
				if rand.Float64() < 0.05 {
					continue
				}

				// Calculate harvest date (spread throughout the month)
				daysInMonth := monthStart.AddDate(0, 1, -1).Day()
				dayOfMonth := 1 + (harvestNum * daysInMonth / hInfo.NoOPHarvestsMonthly)
				if dayOfMonth > daysInMonth {
					dayOfMonth = daysInMonth
				}
				harvestDate := time.Date(monthDate.Year(), monthDate.Month(), dayOfMonth, 9, 0, 0, 0, time.Local)

				// Calculate yield with seasonal and random variation
				// ±5% random noise
				randomFactor := 0.95 + (rand.Float64() * 0.10) // 0.95 to 1.05
				yieldKg := baseYieldPerHarvest * seasonalFactor * randomFactor

				// Create harvest record
				harvest := models.PlantationHarvest{
					ID:           uuid.New(),
					PlantationID: hInfo.PlantationID,
					HarvestDate:  harvestDate,
					YieldKg:      float32(yieldKg),
					CreatedAt:    time.Now(),
				}

				harvestsBuffer = append(harvestsBuffer, harvest)
				plantationHarvests++

				// Batch insert when buffer is full
				if len(harvestsBuffer) >= batchSize {
					if err := s.batchInsertHarvests(ctx, harvestsBuffer); err != nil {
						return fmt.Errorf("failed to batch insert harvests: %w", err)
					}
					harvestsBuffer = harvestsBuffer[:0] // Clear buffer
				}
			}
		}

		totalHarvests += plantationHarvests
		expectedHarvests := hInfo.NoOPHarvestsMonthly * monthsBack
		log.Printf("  ✓ Created %d harvests for %s (expected ~%d over %d months)",
			plantationHarvests, hInfo.PlantationCode, expectedHarvests, monthsBack)
	}

	// Insert remaining harvests
	if len(harvestsBuffer) > 0 {
		if err := s.batchInsertHarvests(ctx, harvestsBuffer); err != nil {
			return fmt.Errorf("failed to batch insert remaining harvests: %w", err)
		}
	}

	log.Printf("Harvests seeded successfully: %d total harvests from %d plantations",
		totalHarvests, len(harvestInfos))
	return nil
}

// batchInsertHarvests inserts multiple harvest records in a single query
func (s *Seeder) batchInsertHarvests(ctx context.Context, harvests []models.PlantationHarvest) error {
	if len(harvests) == 0 {
		return nil
	}

	args := make([]interface{}, 0, len(harvests)*5)
	valuePlaceholders := make([]string, 0, len(harvests))

	for i, h := range harvests {
		offset := i * 5
		valuePlaceholders = append(valuePlaceholders, fmt.Sprintf(
			"($%d, $%d, $%d, $%d, $%d)",
			offset+1, offset+2, offset+3, offset+4, offset+5,
		))
		args = append(args, h.ID, h.PlantationID, h.HarvestDate, h.YieldKg, h.CreatedAt)
	}

	queryBuilder := `INSERT INTO plantation_harvests (id, plantation_id, harvest_date, yield_kg, created_at) VALUES `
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

// getHarvestInfo reads social_riau.csv and returns harvest data
func (s *Seeder) getHarvestInfo(ctx context.Context) ([]HarvestInfo, error) {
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
	noOPHarvestsIdx := findColumnIndex(header, "NoOPHarvestsMonthly")
	amountYieldIdx := findColumnIndex(header, "AmountOPYieldMonthly")
	amountYieldPerHAIdx := findColumnIndex(header, "AmountOPYieldPerHAMonthly")

	if plantationCodeIdx == -1 || noOPHarvestsIdx == -1 || amountYieldIdx == -1 {
		return nil, fmt.Errorf("required harvest columns not found in social CSV")
	}

	var result []HarvestInfo

	// Parse data rows
	for i, record := range records[1:] {
		if len(record) <= amountYieldIdx {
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

		// Parse NoOPHarvestsMonthly
		noHarvestsStr := record[noOPHarvestsIdx]
		noHarvests, err := strconv.Atoi(noHarvestsStr)
		if err != nil || noHarvests <= 0 {
			log.Printf("  Warning: Invalid NoOPHarvestsMonthly '%s' for %s, skipping", noHarvestsStr, plantationCode)
			continue
		}

		// Parse AmountOPYieldMonthly
		yieldStr := record[amountYieldIdx]
		yieldMonthly, err := strconv.ParseFloat(yieldStr, 64)
		if err != nil || yieldMonthly <= 0 {
			log.Printf("  Warning: Invalid AmountOPYieldMonthly '%s' for %s, skipping", yieldStr, plantationCode)
			continue
		}

		// Parse AmountOPYieldPerHAMonthly (optional)
		yieldPerHA := 0.0
		if amountYieldPerHAIdx != -1 && len(record) > amountYieldPerHAIdx {
			if val, err := strconv.ParseFloat(record[amountYieldPerHAIdx], 64); err == nil {
				yieldPerHA = val
			}
		}

		result = append(result, HarvestInfo{
			PlantationID:              plantationID,
			PlantationCode:            plantationCode,
			NoOPHarvestsMonthly:       noHarvests,
			AmountOPYieldMonthly:      yieldMonthly,
			AmountOPYieldPerHAMonthly: yieldPerHA,
		})
	}

	return result, nil
}
