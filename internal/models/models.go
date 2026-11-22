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
