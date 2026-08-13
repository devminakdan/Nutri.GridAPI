package models

import (
	"time"

	"github.com/google/uuid"
)

type Product struct {
	UserID         uuid.UUID  `json:"userId"`
	LocalID        int64      `json:"localId"`
	Name           string     `json:"name"`
	Brand          *string    `json:"brand,omitempty"`
	Barcode        *string    `json:"barcode,omitempty"`
	KcalPer100g    float64    `json:"kcalPer100g"`
	CarbsPer100g   float64    `json:"carbsPer100g"`
	ProteinPer100g float64    `json:"proteinPer100g"`
	FatPer100g     float64    `json:"fatPer100g"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	DeletedAt      *time.Time `json:"deletedAt,omitempty"`
}

type Recipe struct {
	UserID    uuid.UUID    `json:"userId"`
	LocalID   int64        `json:"localId"`
	Name      string       `json:"name"`
	UpdatedAt time.Time    `json:"updatedAt"`
	DeletedAt *time.Time   `json:"deletedAt,omitempty"`
	Items     []RecipeItem `json:"items,omitempty"`
}

type RecipeItem struct {
	Seq            int       `json:"seq"`
	ProductUserID  uuid.UUID `json:"productUserId"`
	ProductLocalID int64     `json:"productLocalId"`
	Grams          float64   `json:"grams"`
}

// RecognizedItem mirrors the Android client's data class for photo dish recognition.
type RecognizedItem struct {
	Name           string  `json:"name"`
	Grams          float64 `json:"grams"`
	KcalPer100g    float64 `json:"kcal_per_100g"`
	CarbsPer100g   float64 `json:"carbs_per_100g"`
	ProteinPer100g float64 `json:"protein_per_100g"`
	FatPer100g     float64 `json:"fat_per_100g"`
}

type RecognizedDish struct {
	Items []RecognizedItem `json:"items"`
}

type RecognizedLabel struct {
	Name           *string  `json:"name,omitempty"`
	KcalPer100g    *float64 `json:"kcal_per_100g,omitempty"`
	CarbsPer100g   *float64 `json:"carbs_per_100g,omitempty"`
	ProteinPer100g *float64 `json:"protein_per_100g,omitempty"`
	FatPer100g     *float64 `json:"fat_per_100g,omitempty"`
}
