package routers

import (
	"net/http"

	"github.com/Juan-Barraza/refineryguard-core/http/handlers"
	"github.com/Juan-Barraza/refineryguard-core/internal/auth"
	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	Database       *pgxpool.Pool
	Auth           *auth.Service
	SecureCookie   bool
	WorkbookImport http.Handler
}

func New(cfg Config) http.Handler {
	mux := http.NewServeMux()
	sessions := handlers.NewSessions(cfg.Auth, cfg.SecureCookie)
	materials := handlers.Materials{Store: inventory.Materials{DB: cfg.Database}}

	mux.HandleFunc("GET /healthz", handlers.Health)
	mux.HandleFunc("GET /readyz", handlers.Readiness(cfg.Database))
	mux.HandleFunc("GET /openapi.yaml", handlers.OpenAPI)
	mux.HandleFunc("GET /docs", handlers.Documentation)
	mux.HandleFunc("GET /docs/{$}", handlers.Documentation)
	mux.HandleFunc("GET /docs/init.js", handlers.DocumentationJS)
	mux.HandleFunc("GET /docs/assets/swagger-ui.css", handlers.SwaggerAsset("/app/swagger-ui", "swagger-ui.css"))
	mux.HandleFunc("GET /docs/assets/swagger-ui-bundle.js", handlers.SwaggerAsset("/app/swagger-ui", "swagger-ui-bundle.js"))
	mux.HandleFunc("POST /api/v1/login", sessions.Login)
	mux.HandleFunc("POST /api/v1/logout", sessions.Require("", sessions.Logout))
	mux.HandleFunc("GET /api/v1/me", sessions.Require("", sessions.Me))
	mux.HandleFunc("GET /api/v1/materials", sessions.Require(auth.MaterialRead, materials.List))
	mux.HandleFunc("GET /api/v1/materials/{code}", sessions.Require(auth.MaterialRead, materials.Detail))
	mux.Handle("POST /api/v1/imports/workbook", cfg.WorkbookImport)
	return mux
}
