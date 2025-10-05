package models

import (
	"time"

	"github.com/google/uuid"
)

// Plantation represents a palm oil plantation
type Plantation struct {
	ID               uuid.UUID
	Name             string
	Description      *string
	LandAreaHectares float32
	PlantedDate      time.Time
	CreatedAt        time.Time
	UpdatedAt        *time.Time
	DeletedAt        *time.Time
}

// Tree represents an individual palm tree
type Tree struct {
	ID           uuid.UUID
	PlantationID uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    *time.Time
	DeletedAt    *time.Time
}

// TreeMetric represents sensor readings for a tree
type TreeMetric struct {
	ID              uuid.UUID
	TreeID          uuid.UUID
	SoilMoisture    float32
	SoilTemperature float32
	AirTemperature  float32
	Timestamp       time.Time
	CreatedAt       time.Time
	UpdatedAt       *time.Time
	DeletedAt       *time.Time
}

// PlantationCoordinate represents GPS coordinates for a plantation
type PlantationCoordinate struct {
	ID           uuid.UUID
	PlantationID uuid.UUID
	Longitude    float64
	Latitude     float64
	CreatedAt    time.Time
	UpdatedAt    *time.Time
	DeletedAt    *time.Time
}

// PlantationHarvest represents harvest records
type PlantationHarvest struct {
	ID           uuid.UUID
	PlantationID uuid.UUID
	YieldKg      float32
	HarvestDate  time.Time
	CreatedAt    time.Time
	UpdatedAt    *time.Time
	DeletedAt    *time.Time
}
