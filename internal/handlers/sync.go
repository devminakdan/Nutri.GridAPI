package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/models"
)

type SyncHandler struct {
	DB *pgxpool.Pool
}

type pushRequest struct {
	Products []models.Product `json:"products"`
	Recipes  []models.Recipe  `json:"recipes"`
}

// Push  POST /v1/sync/push — client uploads its own user-created products & recipes
// (INSERT ... ON CONFLICT DO UPDATE keyed on (user_id, local_id)).
func (h *SyncHandler) Push(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "no user")
		return
	}

	var body pushRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}

	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "tx")
		return
	}
	defer tx.Rollback(r.Context())

	for _, p := range body.Products {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO public_products
			  (user_id, local_id, name, brand, barcode,
			   kcal_per_100g, carbs_per_100g, protein_per_100g, fat_per_100g,
			   updated_at, deleted_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (user_id, local_id) DO UPDATE SET
			  name             = EXCLUDED.name,
			  brand            = EXCLUDED.brand,
			  barcode          = EXCLUDED.barcode,
			  kcal_per_100g    = EXCLUDED.kcal_per_100g,
			  carbs_per_100g   = EXCLUDED.carbs_per_100g,
			  protein_per_100g = EXCLUDED.protein_per_100g,
			  fat_per_100g     = EXCLUDED.fat_per_100g,
			  updated_at       = EXCLUDED.updated_at,
			  deleted_at       = EXCLUDED.deleted_at
			WHERE public_products.updated_at < EXCLUDED.updated_at`,
			userID, p.LocalID, p.Name, p.Brand, p.Barcode,
			p.KcalPer100g, p.CarbsPer100g, p.ProteinPer100g, p.FatPer100g,
			p.UpdatedAt, p.DeletedAt,
		)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "products: "+err.Error())
			return
		}
	}

	for _, rec := range body.Recipes {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO public_recipes (user_id, local_id, name, updated_at, deleted_at)
			VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (user_id, local_id) DO UPDATE SET
			  name       = EXCLUDED.name,
			  updated_at = EXCLUDED.updated_at,
			  deleted_at = EXCLUDED.deleted_at
			WHERE public_recipes.updated_at < EXCLUDED.updated_at`,
			userID, rec.LocalID, rec.Name, rec.UpdatedAt, rec.DeletedAt,
		)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "recipes: "+err.Error())
			return
		}

		// Items are replaced wholesale on each push — recipe edits on the
		// client are rare and the item set is small.
		if _, err := tx.Exec(r.Context(),
			`DELETE FROM public_recipe_items WHERE user_id = $1 AND recipe_local_id = $2`,
			userID, rec.LocalID,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "items purge: "+err.Error())
			return
		}
		for _, it := range rec.Items {
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO public_recipe_items
				  (user_id, recipe_local_id, seq, product_user_id, product_local_id, grams)
				VALUES ($1,$2,$3,$4,$5,$6)`,
				userID, rec.LocalID, it.Seq, it.ProductUserID, it.ProductLocalID, it.Grams,
			); err != nil {
				writeError(w, http.StatusInternalServerError, "items: "+err.Error())
				return
			}
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "commit")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"products": len(body.Products),
		"recipes":  len(body.Recipes),
	})
}
