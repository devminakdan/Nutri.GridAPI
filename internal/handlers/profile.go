package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/danilminakov/nutrigrid-server/internal/models"
)

type ProfileHandler struct {
	DB *pgxpool.Pool
}

type profileView struct {
	Handle  string          `json:"handle"`
	UserID  uuid.UUID       `json:"userId"`
	Recipes []models.Recipe `json:"recipes"`
}

// GET /v1/profile/{handle}
func (h *ProfileHandler) Get(w http.ResponseWriter, r *http.Request) {
	handle := strings.ToLower(chi.URLParam(r, "handle"))
	if handle == "" {
		writeError(w, http.StatusBadRequest, "handle required")
		return
	}

	var userID uuid.UUID
	var canonicalHandle string
	err := h.DB.QueryRow(r.Context(),
		`SELECT id, handle FROM users WHERE lower(handle) = $1`, handle,
	).Scan(&userID, &canonicalHandle)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such user")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	rows, err := h.DB.Query(r.Context(), `
		SELECT local_id, name, updated_at
		  FROM public_recipes
		 WHERE user_id = $1 AND deleted_at IS NULL
		 ORDER BY updated_at DESC`, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}
	defer rows.Close()

	view := profileView{Handle: canonicalHandle, UserID: userID, Recipes: []models.Recipe{}}
	for rows.Next() {
		var rec models.Recipe
		rec.UserID = userID
		if err := rows.Scan(&rec.LocalID, &rec.Name, &rec.UpdatedAt); err != nil {
			continue
		}
		view.Recipes = append(view.Recipes, rec)
	}
	writeJSON(w, http.StatusOK, view)
}

type recipeView struct {
	models.Recipe
	Products []models.Product `json:"products"`
}

// GET /v1/profile/{handle}/recipe/{localId}
// Returns the recipe together with every referenced product inline,
// so the client can create local copies without a second round trip.
func (h *ProfileHandler) Recipe(w http.ResponseWriter, r *http.Request) {
	handle := strings.ToLower(chi.URLParam(r, "handle"))
	localIDStr := chi.URLParam(r, "localId")
	localID, err := strconv.ParseInt(localIDStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad localId")
		return
	}

	var userID uuid.UUID
	err = h.DB.QueryRow(r.Context(),
		`SELECT id FROM users WHERE lower(handle) = $1`, handle,
	).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such user")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	var rec models.Recipe
	rec.UserID = userID
	rec.LocalID = localID
	err = h.DB.QueryRow(r.Context(), `
		SELECT name, updated_at
		  FROM public_recipes
		 WHERE user_id = $1 AND local_id = $2 AND deleted_at IS NULL`,
		userID, localID,
	).Scan(&rec.Name, &rec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such recipe")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	itemRows, err := h.DB.Query(r.Context(), `
		SELECT seq, product_user_id, product_local_id, grams
		  FROM public_recipe_items
		 WHERE user_id = $1 AND recipe_local_id = $2
		 ORDER BY seq`, userID, localID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}
	defer itemRows.Close()

	type refKey struct {
		user  uuid.UUID
		local int64
	}
	var items []models.RecipeItem
	seenProducts := map[refKey]struct{}{}
	for itemRows.Next() {
		var it models.RecipeItem
		if err := itemRows.Scan(&it.Seq, &it.ProductUserID, &it.ProductLocalID, &it.Grams); err != nil {
			continue
		}
		items = append(items, it)
		seenProducts[refKey{it.ProductUserID, it.ProductLocalID}] = struct{}{}
	}
	rec.Items = items

	// Inline products referenced by this recipe.
	products := make([]models.Product, 0, len(seenProducts))
	for k := range seenProducts {
		var p models.Product
		p.UserID = k.user
		p.LocalID = k.local
		err := h.DB.QueryRow(r.Context(), `
			SELECT name, brand, barcode,
			       kcal_per_100g, carbs_per_100g, protein_per_100g, fat_per_100g,
			       updated_at
			  FROM public_products
			 WHERE user_id = $1 AND local_id = $2 AND deleted_at IS NULL`,
			k.user, k.local,
		).Scan(&p.Name, &p.Brand, &p.Barcode,
			&p.KcalPer100g, &p.CarbsPer100g, &p.ProteinPer100g, &p.FatPer100g,
			&p.UpdatedAt)
		if err != nil {
			// A referenced product may be missing if the owner deleted it
			// after publishing. We skip it silently; the client will show a
			// stub with just name+grams from the recipe row.
			continue
		}
		products = append(products, p)
	}

	writeJSON(w, http.StatusOK, recipeView{Recipe: rec, Products: products})
}
