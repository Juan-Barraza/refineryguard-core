package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/analysis"
	"github.com/jackc/pgx/v5/pgtype"
)

type Analyses struct {
	Store analysis.Store
}

func (a Analyses) Start(w http.ResponseWriter, r *http.Request) {
	format, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if format != "application/json" || err != nil || len(key) < 8 || len(key) > 128 {
		writeError(w, 422, "ANALYSIS_INVALID", "Envía JSON y una Idempotency-Key de 8 a 128 caracteres.", nil)
		return
	}
	var input analysis.Start
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF || input.Validate() != nil {
		writeError(w, 422, "ANALYSIS_INVALID", "Envía de 1 a 100 códigos únicos, de 1 a 1000 iteraciones y modo OPERATING.", nil)
		return
	}
	if a.Store.DB == nil {
		writeError(w, 503, "ANALYSIS_UNAVAILABLE", "El servicio de análisis no está disponible.", nil)
		return
	}
	current := r.Context().Value(sessionKey{}).(requestSession)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	job, err := a.Store.Enqueue(ctx, current.profile.UserID, key, input)
	switch {
	case errors.Is(err, analysis.ErrInvalid):
		writeError(w, 422, "SNAPSHOT_INVALID", err.Error(), nil)
	case errors.Is(err, analysis.ErrConflict):
		writeError(w, 409, "IDEMPOTENCY_CONFLICT", "La clave ya se usó con una solicitud diferente.", nil)
	case err != nil:
		writeError(w, 503, "ANALYSIS_UNAVAILABLE", "No se pudo encolar el análisis.", err)
	default:
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		writeJSON(w, 202, job)
	}
}

func (a Analyses) Get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("jobId")
	var parsed pgtype.UUID
	if id != "latest" && (len(id) != 36 || parsed.Scan(id) != nil) {
		writeError(w, 404, "JOB_NOT_FOUND", "Trabajo no encontrado.", nil)
		return
	}
	if a.Store.DB == nil {
		writeError(w, 503, "ANALYSIS_UNAVAILABLE", "El servicio de análisis no está disponible.", nil)
		return
	}
	current := r.Context().Value(sessionKey{}).(requestSession)
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	job, err := a.Store.Get(ctx, current.profile.UserID, id)
	switch {
	case errors.Is(err, analysis.ErrNotFound):
		writeError(w, 404, "JOB_NOT_FOUND", "Trabajo no encontrado.", nil)
	case err != nil:
		writeError(w, 503, "ANALYSIS_UNAVAILABLE", "No se pudo consultar el trabajo.", err)
	default:
		writeJSON(w, 200, job)
	}
}
