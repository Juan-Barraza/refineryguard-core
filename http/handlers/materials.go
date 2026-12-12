package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
	"github.com/jackc/pgx/v5"
)

type Materials struct{ Store inventory.Materials }

func positiveParam(q url.Values, name string, fallback, max int64) (int64, bool) {
	values, ok := q[name]
	if !ok {
		return fallback, true
	}
	if len(values) != 1 {
		return 0, false
	}
	number, err := strconv.ParseInt(values[0], 10, 32)
	return number, err == nil && number >= 1 && number <= max
}

func (h Materials) List(w http.ResponseWriter, r *http.Request) {
	q, queryErr := url.ParseQuery(r.URL.RawQuery)
	page, pageOK := positiveParam(q, "page", 1, 2147483647)
	size, sizeOK := positiveParam(q, "page_size", 25, 100)
	class := q.Get("class")
	search := strings.TrimSpace(q.Get("q"))
	if queryErr != nil || !pageOK || !sizeOK || len(q["class"]) > 1 || len(q["q"]) > 1 ||
		!utf8.ValidString(search) || strings.ContainsRune(search, 0) || utf8.RuneCountInString(search) > 120 ||
		(class != "" && (len(class) != 1 || !strings.Contains("ABCDE", class))) {
		writeError(w, 422, "INVALID_MATERIAL_FILTER", "Revisa la página, el tamaño, la clase y el texto de búsqueda.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result, err := h.Store.List(ctx, class, search, page, size)
	if err != nil {
		writeError(w, 503, "MATERIALS_UNAVAILABLE", "La consulta de materiales no está disponible.", err)
		return
	}
	writeJSON(w, 200, result)
}

func (h Materials) Detail(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if code == "" || utf8.RuneCountInString(code) > 80 || strings.Contains(code, "\x00") {
		writeError(w, 404, "MATERIAL_NOT_FOUND", "Material no encontrado.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	profile := r.Context().Value(sessionKey{}).(requestSession).profile
	owner := ""
	if profile.Can("policy:simulate") {
		owner = profile.UserID
	}
	result, err := h.Store.Detail(ctx, code, owner)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, 404, "MATERIAL_NOT_FOUND", "Material no encontrado.", nil)
	case err != nil:
		writeError(w, 503, "MATERIALS_UNAVAILABLE", "El detalle del material no está disponible.", err)
	default:
		writeJSON(w, 200, result)
	}
}
