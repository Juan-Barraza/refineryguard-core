package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Readiness(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		checks := map[string]string{"postgres": "unavailable", "schema": "unavailable"}
		status, code := "not_ready", http.StatusServiceUnavailable
		if db != nil && db.Ping(ctx) == nil {
			checks["postgres"] = "ok"
			var migrated bool
			err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM core.schema_migrations WHERE version=$1)", postgres.RequiredMigration).Scan(&migrated)
			if err == nil && migrated {
				checks["schema"] = "ok"
				status, code = "ready", http.StatusOK
			}
		}
		writeJSON(w, code, map[string]any{"status": status, "checks": checks})
	}
}
