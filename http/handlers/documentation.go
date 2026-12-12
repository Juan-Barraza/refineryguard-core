package handlers

import (
	_ "embed"
	"net/http"
	"path/filepath"

	contractsv1 "github.com/Juan-Barraza/refineryguard-core/contracts/v1"
)

//go:embed docs/index.html
var docsHTML []byte

//go:embed docs/init.js
var docsJS []byte

func OpenAPI(w http.ResponseWriter, r *http.Request) {
	serveDoc(w, "application/yaml; charset=utf-8", contractsv1.CoreOpenAPI)
}

func Documentation(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/docs" {
		http.Redirect(w, r, "/docs/", http.StatusPermanentRedirect)
		return
	}
	serveDoc(w, "text/html; charset=utf-8", docsHTML)
}

func DocumentationJS(w http.ResponseWriter, r *http.Request) {
	serveDoc(w, "text/javascript; charset=utf-8", docsJS)
}

func SwaggerAsset(dir, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, filepath.Join(dir, name))
	}
}

func serveDoc(w http.ResponseWriter, contentType string, content []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(content)
}
