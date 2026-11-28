package domain_config

import (
	"encoding/json"
	"net/http"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RegisterRoutes exposes the public app config: { "<key>": <json>, ... } from the app_config table.
func RegisterRoutes(r chi.Router, db *pgxpool.Pool) {
	r.Get("/config", func(w http.ResponseWriter, req *http.Request) {
		rows, err := db.Query(req.Context(), `SELECT key, value FROM app_config`)
		if err != nil {
			utils.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load config"})
			return
		}
		defer rows.Close()
		out := map[string]json.RawMessage{}
		for rows.Next() {
			var k string
			var v []byte
			if err := rows.Scan(&k, &v); err == nil {
				out[k] = v
			}
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		utils.WriteJSON(w, http.StatusOK, out)
	})
}