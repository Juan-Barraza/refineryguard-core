package routers

import (
	"net/http"

	"github.com/Juan-Barraza/refineryguard-core/http/handlers"
)

func New(workbookImport http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handlers.Health)
	mux.Handle("POST /api/v1/imports/workbook", workbookImport)
	return mux
}
