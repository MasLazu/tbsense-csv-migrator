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
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mfaziz/tbsense-csv-migrator/internal/models"
)

// DataloggerReading holds temperature readings for a sample point
type DataloggerReading struct {
	PlantationCode string
	SamplePoint    string
	Temperatures   [25]float64 // TempHr1 to TempHr25
}

// EnvironmentalData holds soil and environmental metrics
type EnvironmentalData struct {
	PlantationCode string
	SamplePoint    string
	SoilMoisture   float64
	SoilpH         float64
	AirTemp        float64
	AirHumidity    float64
}

// SeedTreeMetricsEnhanced creates metrics for all trees based on sample point data
func (s *Seeder) SeedTreeMetricsEnhanced(ctx context.Context) error {
	log.Println("Seeding tree metrics with soil data...")

	// Read datalogger readings (temperature data)
	readings, err := s.getDataloggerReadings()
	if err != nil {
		return fmt.Errorf("failed to get datalogger readings: %w", err)
	}

	// Read environmental data (soil moisture, pH, etc.)
	envData, err := s.getEnvironmentalData()
	if err != nil {
		log.Printf("  Warning: Could not load environmental data: %v", err)
		envData = make(map[string]EnvironmentalData) // Continue without soil data
	}

	// Get all trees grouped by plantation and sample point
	treesQuery := `
		SELECT t.id, p.name as plantation_code
		FROM trees t
		JOIN plantations p ON t.plantation_id = p.id
		ORDER BY p.name, t.id
	`
	rows, err := s.pool.Query(ctx, treesQuery)
	if err != nil {
		return fmt.Errorf("failed to query trees: %w", err)
	}
	defer rows.Close()

	// Group trees by plantation
	type TreeInfo struct {
		ID             uuid.UUID
		PlantationCode string
	}
	var trees []TreeInfo
	for rows.Next() {
		var t TreeInfo
		if err := rows.Scan(&t.ID, &t.PlantationCode); err != nil {
			return fmt.Errorf("failed to scan tree: %w", err)
		}
		trees = append(trees, t)
	}

	if len(trees) == 0 {
		log.Println("  No trees found to create metrics for")
		return nil
	}

	// Group trees by plantation for sample point assignment
	plantationTrees := make(map[string][]uuid.UUID)
	for _, t := range trees {
		plantationTrees[t.PlantationCode] = append(plantationTrees[t.PlantationCode], t.ID)
	}

	totalMetrics := 0
	skippedPlantations := 0
	baseDate := time.Now().AddDate(0, 0, -7) // One week ago
	batchSize := 1000                        // Batch insert size

	// For each plantation
	for plantationCode, treeIDs := range plantationTrees {
		treesInPlantation := len(treeIDs)
		treesPerPoint := treesInPlantation / 4
		if treesPerPoint == 0 {
			treesPerPoint = 1 // At least 1 tree per point
		}

		// Check if ANY sample point has datalogger data
		hasAnyDatalogger := false
		for pointIdx := 1; pointIdx <= 4; pointIdx++ {
			samplePoint := fmt.Sprintf("T%d", pointIdx)
			readingKey := plantationCode + "-" + samplePoint
			if _, exists := readings[readingKey]; exists {
				hasAnyDatalogger = true
				break
			}
		}

		// Skip plantation entirely if no datalogger data
		if !hasAnyDatalogger {
			log.Printf("  ⊗ Skipping plantation %s (no datalogger data for any sample point)", plantationCode)
			skippedPlantations++
			continue
		}

		// Batch buffer for metrics
		var metricsBuffer []models.TreeMetric

		// Process each of the 4 sample points (T1-T4)
		for pointIdx := 1; pointIdx <= 4; pointIdx++ {
			samplePoint := fmt.Sprintf("T%d", pointIdx)

			// Get readings for this sample point
			readingKey := plantationCode + "-" + samplePoint
			reading, hasReading := readings[readingKey]
			if !hasReading {
				log.Printf("  ⊗ Skipping %s (no datalogger reading)", readingKey)
				continue // Skip this sample point if no data
			}

			// Get environmental data for this sample point
			envKey := plantationCode + "-" + samplePoint
			env, hasEnv := envData[envKey]
			if !hasEnv {
				// Use default values
				env = EnvironmentalData{
					SoilMoisture: 6.5, // Mid-range on 1-10 scale
					SoilpH:       5.5, // Typical tropical soil pH
					AirTemp:      27.5,
					AirHumidity:  75.0,
				}
			}

			// Assign trees to this sample point
			startIdx := (pointIdx - 1) * treesPerPoint
			endIdx := pointIdx * treesPerPoint
			if pointIdx == 4 {
				endIdx = treesInPlantation // Last group gets remainder
			}
			if endIdx > treesInPlantation {
				endIdx = treesInPlantation
			}

			pointTrees := treeIDs[startIdx:endIdx]

			// Create 25 hourly metrics for each tree in this sample point
			for _, treeID := range pointTrees {
				for hour := 0; hour < 25; hour++ {
					// Add small variation per tree (±0.3°C) to make data realistic
					airTempVariation := (rand.Float64() - 0.5) * 0.6 // ±0.3°C
					airTemp := reading.Temperatures[hour] + airTempVariation

					// Soil temperature is typically 2°C cooler than air
					soilTemp := airTemp - 2.0

					// Small variation in soil moisture (±0.2 on scale)
					soilMoistureVariation := (rand.Float64() - 0.5) * 0.4
					soilMoisture := env.SoilMoisture + soilMoistureVariation

					// Record timestamp (one week ago, hour by hour)
					timestamp := baseDate.Add(time.Duration(hour) * time.Hour)

					metric := models.TreeMetric{
						ID:              uuid.New(),
						TreeID:          treeID,
						AirTemperature:  float32(airTemp),
						SoilTemperature: float32(soilTemp),
						SoilMoisture:    float32(soilMoisture),
						Timestamp:       timestamp,
						CreatedAt:       time.Now(),
					}

					metricsBuffer = append(metricsBuffer, metric)

					// Batch insert when buffer reaches batch size
					if len(metricsBuffer) >= batchSize {
						if err := s.batchInsertMetrics(ctx, metricsBuffer); err != nil {
							return fmt.Errorf("failed to batch insert metrics: %w", err)
						}
						totalMetrics += len(metricsBuffer)
						metricsBuffer = metricsBuffer[:0] // Clear buffer
					}
				}
			}
		}

		// Insert remaining buffered metrics for this plantation
		if len(metricsBuffer) > 0 {
			if err := s.batchInsertMetrics(ctx, metricsBuffer); err != nil {
				return fmt.Errorf("failed to batch insert remaining metrics: %w", err)
			}
			totalMetrics += len(metricsBuffer)
		}

		log.Printf("  ✓ Created metrics for %d trees in %s (25 readings each)",
			treesInPlantation, plantationCode)
	}

	log.Printf("Tree metrics seeded successfully: %d total metrics for %d trees (%d plantations skipped)",
		totalMetrics, len(trees), skippedPlantations)
	return nil
}

// batchInsertMetrics inserts a batch of tree metrics
func (s *Seeder) batchInsertMetrics(ctx context.Context, metrics []models.TreeMetric) error {
	if len(metrics) == 0 {
		return nil
	}

	args := make([]interface{}, 0, len(metrics)*7)
	valuePlaceholders := make([]string, 0, len(metrics))

	for i, m := range metrics {
		offset := i * 7
		valuePlaceholders = append(valuePlaceholders, fmt.Sprintf(
			"($%d, $%d, $%d, $%d, $%d, $%d, $%d)",
			offset+1, offset+2, offset+3, offset+4, offset+5, offset+6, offset+7,
		))
		args = append(args, m.ID, m.TreeID, m.AirTemperature, m.SoilTemperature,
			m.SoilMoisture, m.Timestamp, m.CreatedAt)
	}

	// Build full query
	queryBuilder := `INSERT INTO tree_metrics (id, tree_id, air_temperature, soil_temperature, soil_moisture, timestamp, created_at) VALUES `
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

// getDataloggerReadings reads temperature data from dataloggers_riau.csv
func (s *Seeder) getDataloggerReadings() (map[string]DataloggerReading, error) {
	csvPath := filepath.Join(s.dataDir, "dataloggers_riau.csv")
	file, err := os.Open(csvPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open dataloggers CSV: %w", err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("failed to read dataloggers CSV: %w", err)
	}

	if len(records) < 2 {
		return nil, fmt.Errorf("dataloggers CSV is empty or missing header")
	}

	header := records[0]
	plantationCodeIdx := findColumnIndex(header, "PlantationCode")
	samplePointIdx := findColumnIndex(header, "SamplePoint")

	if plantationCodeIdx == -1 || samplePointIdx == -1 {
		return nil, fmt.Errorf("required columns not found in dataloggers CSV")
	}

	// Find TempHr1-25 columns
	tempIndices := make([]int, 25)
	for i := 1; i <= 25; i++ {
		colName := fmt.Sprintf("TempHr%d", i)
		tempIndices[i-1] = findColumnIndex(header, colName)
		if tempIndices[i-1] == -1 {
			return nil, fmt.Errorf("temperature column %s not found", colName)
		}
	}

	result := make(map[string]DataloggerReading)

	for _, record := range records[1:] {
		if len(record) < len(header) {
			continue
		}

		plantationCode := record[plantationCodeIdx]
		samplePoint := record[samplePointIdx]
		if plantationCode == "" || samplePoint == "" {
			continue
		}

		reading := DataloggerReading{
			PlantationCode: plantationCode,
			SamplePoint:    samplePoint,
		}

		// Parse temperatures
		allValid := true
		for i := 0; i < 25; i++ {
			tempStr := record[tempIndices[i]]
			temp, err := strconv.ParseFloat(tempStr, 64)
			if err != nil {
				allValid = false
				break
			}
			reading.Temperatures[i] = temp
		}

		if allValid {
			key := plantationCode + "-" + samplePoint
			result[key] = reading
		}
	}

	return result, nil
}

// getEnvironmentalData reads soil and environmental metrics from environmental_riau.csv
func (s *Seeder) getEnvironmentalData() (map[string]EnvironmentalData, error) {
	csvPath := filepath.Join(s.dataDir, "environmental_riau.csv")
	file, err := os.Open(csvPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open environmental CSV: %w", err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("failed to read environmental CSV: %w", err)
	}

	if len(records) < 2 {
		return nil, fmt.Errorf("environmental CSV is empty or missing header")
	}

	header := records[0]
	plantationCodeIdx := findColumnIndex(header, "PlantationCode")

	if plantationCodeIdx == -1 {
		return nil, fmt.Errorf("PlantationCode column not found in environmental CSV")
	}

	result := make(map[string]EnvironmentalData)

	// For each sample point (T1-T4), find the respective columns
	for pointIdx := 1; pointIdx <= 4; pointIdx++ {
		samplePoint := fmt.Sprintf("T%d", pointIdx)

		// Find columns for this sample point
		soilMoistureCol := fmt.Sprintf("SoilMoistureT%d", pointIdx)
		soilpHCol := fmt.Sprintf("SoilpHT%d", pointIdx)
		airTempCol := fmt.Sprintf("AirTempT%d", pointIdx)
		airHumidityCol := fmt.Sprintf("AirHumidityT%d", pointIdx)

		soilMoistureIdx := findColumnIndex(header, soilMoistureCol)
		soilpHIdx := findColumnIndex(header, soilpHCol)
		airTempIdx := findColumnIndex(header, airTempCol)
		airHumidityIdx := findColumnIndex(header, airHumidityCol)

		// Process each row
		for _, record := range records[1:] {
			if len(record) <= plantationCodeIdx {
				continue
			}

			plantationCode := record[plantationCodeIdx]
			if plantationCode == "" {
				continue
			}

			env := EnvironmentalData{
				PlantationCode: plantationCode,
				SamplePoint:    samplePoint,
			}

			// Parse values (use defaults if missing)
			if soilMoistureIdx != -1 && len(record) > soilMoistureIdx {
				if val, err := strconv.ParseFloat(record[soilMoistureIdx], 64); err == nil {
					env.SoilMoisture = val
				} else {
					env.SoilMoisture = 6.5 // Default
				}
			}

			if soilpHIdx != -1 && len(record) > soilpHIdx {
				if val, err := strconv.ParseFloat(record[soilpHIdx], 64); err == nil {
					env.SoilpH = val
				} else {
					env.SoilpH = 5.5 // Default
				}
			}

			if airTempIdx != -1 && len(record) > airTempIdx {
				if val, err := strconv.ParseFloat(record[airTempIdx], 64); err == nil {
					env.AirTemp = val
				} else {
					env.AirTemp = 27.5 // Default
				}
			}

			if airHumidityIdx != -1 && len(record) > airHumidityIdx {
				if val, err := strconv.ParseFloat(record[airHumidityIdx], 64); err == nil {
					env.AirHumidity = val
				} else {
					env.AirHumidity = 75.0 // Default
				}
			}

			key := plantationCode + "-" + samplePoint
			result[key] = env
		}
	}

	return result, nil
}

// GetValidPlantationCodes returns the set of plantation codes that have COMPLETE metrics data
// (both datalogger readings AND environmental data)
func (s *Seeder) GetValidPlantationCodes() (map[string]bool, error) {
	// Get plantations with datalogger readings
	readings, err := s.getDataloggerReadings()
	if err != nil {
		return nil, err
	}

	dataloggerCodes := make(map[string]bool)
	for key := range readings {
		parts := strings.Split(key, "-")
		if len(parts) >= 2 {
			// Reconstruct plantation code (everything except the last part which is T1/T2/etc)
			plantationCode := strings.Join(parts[:len(parts)-1], "-")
			dataloggerCodes[plantationCode] = true
		}
	}

	// Get plantations with environmental data
	envData, err := s.getEnvironmentalData()
	if err != nil {
		return nil, err
	}

	environmentalCodes := make(map[string]bool)
	for key := range envData {
		parts := strings.Split(key, "-")
		if len(parts) >= 2 {
			// Reconstruct plantation code (everything except the last part which is T1/T2/etc)
			plantationCode := strings.Join(parts[:len(parts)-1], "-")
			environmentalCodes[plantationCode] = true
		}
	}

	// Only include plantations that have BOTH datalogger AND environmental data
	validCodes := make(map[string]bool)
	for code := range dataloggerCodes {
		if environmentalCodes[code] {
			validCodes[code] = true
		}
	}

	return validCodes, nil
}
