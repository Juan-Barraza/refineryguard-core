package routers

import (
	"net/http"

	"github.com/Juan-Barraza/refineryguard-core/http/handlers"
	"github.com/Juan-Barraza/refineryguard-core/internal/analysis"
	"github.com/Juan-Barraza/refineryguard-core/internal/auth"
	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
	"github.com/Juan-Barraza/refineryguard-core/internal/operations"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	Database       *pgxpool.Pool
	Auth           *auth.Service
	SecureCookie   bool
	WebOrigin      string
	WorkbookImport http.Handler
	AnalyticsURL   string
	AnalyticsToken string
}

func New(cfg Config) http.Handler {
	mux := http.NewServeMux()
	sessions := handlers.NewSessions(cfg.Auth, cfg.SecureCookie, cfg.WebOrigin)
	analyses := handlers.Analyses{Store: analysis.Store{DB: cfg.Database}}
	overview := handlers.Overview{Store: inventory.Overview{DB: cfg.Database}}
	opsStore := operations.Store{DB: cfg.Database}
	ops := handlers.Operations{Store: opsStore, Assistant: operations.NewAssistant(opsStore, cfg.AnalyticsURL, cfg.AnalyticsToken)}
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
	mux.HandleFunc("GET /api/v1/dashboard", sessions.Require(auth.MaterialRead, overview.Dashboard))
	mux.HandleFunc("GET /api/v1/suppliers", sessions.Require(auth.MaterialRead, overview.Suppliers))
	mux.HandleFunc("GET /api/v1/plans", sessions.Require(auth.MaterialRead, overview.Plans))
	mux.HandleFunc("GET /api/v1/purchase-orders", sessions.Require(auth.MaterialRead, overview.Orders))
	mux.HandleFunc("GET /api/v1/recommendations", sessions.Require("recommendations:read", overview.Recommendations))
	mux.HandleFunc("GET /api/v1/recommendations/{recommendationId}", sessions.Require("recommendations:read", overview.Recommendation))
	mux.HandleFunc("POST /api/v1/analyses", sessions.RequireMutation(analysis.Permission, analyses.Start))
	mux.HandleFunc("GET /api/v1/jobs/{jobId}", sessions.Require(analysis.Permission, analyses.Get))
	mux.HandleFunc("GET /api/v1/tasks", sessions.Require("tasks:read", overview.Tasks))
	mux.HandleFunc("GET /api/v1/alerts", sessions.Require("alerts:read", overview.Alerts))
	mux.HandleFunc("POST /api/v1/alerts/{alertId}/read", sessions.RequireMutation("alerts:read", ops.ReadAlert))
	mux.HandleFunc("GET /api/v1/plans/{planId}/reservations", sessions.Require(auth.MaterialRead, overview.Reservations))
	mux.HandleFunc("POST /api/v1/plans/{planId}/reservations", sessions.RequireMutation("reservations:write", ops.Reservation("reserve")))
	mux.HandleFunc("POST /api/v1/plans/{planId}/reservations/{reservationId}/release", sessions.RequireMutation("reservations:write", ops.Reservation("release")))
	mux.HandleFunc("POST /api/v1/plans/{planId}/reservations/{reservationId}/consume", sessions.RequireMutation("reservations:consume", ops.Reservation("consume")))
	mux.HandleFunc("POST /api/v1/recommendations/{recommendationId}/apply-policy", sessions.RequireMutation("policy:apply", ops.Decide("apply-policy")))
	mux.HandleFunc("POST /api/v1/plans", sessions.RequireMutation("plans:write", ops.Plan))
	mux.HandleFunc("PATCH /api/v1/plans/{planId}", sessions.RequireMutation("plans:write", ops.Plan))
	mux.HandleFunc("POST /api/v1/recommendations/{recommendationId}/validate", sessions.RequireMutation("recommendations:validate", ops.Decide("validate")))
	mux.HandleFunc("POST /api/v1/recommendations/{recommendationId}/approve", sessions.RequireMutation("recommendations:approve", ops.Decide("approve")))
	mux.HandleFunc("POST /api/v1/recommendations/{recommendationId}/reject", sessions.RequireMutation("recommendations:reject", ops.Decide("reject")))
	mux.HandleFunc("POST /api/v1/purchase-orders", sessions.RequireMutation("purchases:write", ops.Purchase))
	mux.HandleFunc("POST /api/v1/purchase-orders/{purchaseOrderId}/events", sessions.RequireMutation("purchases:events", ops.OrderEvent))
	mux.HandleFunc("GET /api/v1/inventory/movements", sessions.Require(auth.MaterialRead, overview.Movements))
	mux.HandleFunc("POST /api/v1/inventory/movements", sessions.RequireMutation("inventory:write", ops.Movement))
	mux.HandleFunc("POST /api/v1/assistant/chat", sessions.RequireMutation(auth.MaterialRead, ops.Chat))
	mux.Handle("POST /api/v1/imports/workbook", cfg.WorkbookImport)
	return mux
}
