package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/workbookimport"
)

const maxUploadSize = workbookimport.MaxWorkbookSize + (1 << 20)

type WorkbookImport struct {
	databaseURL string
	tokenDigest [sha256.Size]byte
	enabled     bool
	active      chan struct{}
}

func NewWorkbookImport(databaseURL, token string) *WorkbookImport {
	token = strings.TrimSpace(token)
	return &WorkbookImport{
		databaseURL: databaseURL,
		tokenDigest: sha256.Sum256([]byte(token)),
		enabled:     databaseURL != "" && len(token) >= 32,
		active:      make(chan struct{}, 1),
	}
}

func (h *WorkbookImport) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Request-ID", rand.Text())
	if !h.enabled {
		importError(w, http.StatusServiceUnavailable, "IMPORT_DISABLED", "Configura la conexión y un WORKBOOK_IMPORT_TOKEN de al menos 32 caracteres.")
		return
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	digest := sha256.Sum256([]byte(token))
	if !ok || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(digest[:], h.tokenDigest[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		importError(w, http.StatusUnauthorized, "INVALID_IMPORT_TOKEN", "Credencial de importación inválida.")
		return
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		importError(w, http.StatusUnsupportedMediaType, "INVALID_UPLOAD_TYPE", "Envía multipart/form-data con un archivo en el campo file.")
		return
	}
	if r.ContentLength > maxUploadSize {
		importError(w, http.StatusRequestEntityTooLarge, "WORKBOOK_TOO_LARGE", "El Excel supera el límite de carga.")
		return
	}
	select {
	case h.active <- struct{}{}:
		defer func() { <-h.active }()
	default:
		w.Header().Set("Retry-After", "5")
		importError(w, http.StatusTooManyRequests, "IMPORT_IN_PROGRESS", "Ya hay una carga en curso. Intenta de nuevo en unos segundos.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	form, err := r.MultipartReader()
	if err != nil {
		importError(w, http.StatusBadRequest, "INVALID_MULTIPART", "El formulario multipart no es válido.")
		return
	}
	part, err := form.NextPart()
	if err != nil {
		multipartError(w, err)
		return
	}
	if part.FormName() != "file" || part.FileName() == "" {
		importError(w, http.StatusBadRequest, "MISSING_WORKBOOK", "Envía exactamente un archivo en el campo file.")
		return
	}
	prepared, err := workbookimport.Validate(part, part.FileName(), workbookimport.ValidateOptions{})
	if err != nil {
		var limit *http.MaxBytesError
		switch {
		case errors.Is(err, workbookimport.ErrTooLarge), errors.As(err, &limit):
			importError(w, http.StatusRequestEntityTooLarge, "WORKBOOK_TOO_LARGE", "El Excel supera 32 MiB.")
		case errors.Is(err, io.ErrUnexpectedEOF):
			multipartError(w, err)
		default:
			importError(w, http.StatusUnprocessableEntity, "INVALID_WORKBOOK", err.Error())
		}
		return
	}
	_, err = form.NextPart()
	if err != io.EOF {
		multipartError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := prepared.Import(ctx, h.databaseURL)
	if err != nil {
		log.Printf("importar Excel request_id=%s: %v", w.Header().Get("X-Request-ID"), err)
		importError(w, http.StatusInternalServerError, "IMPORT_FAILED", "No se pudo confirmar la carga en PostgreSQL. Revisa el log de Core.")
		return
	}
	status := http.StatusOK
	if result.Status == "imported" {
		status = http.StatusCreated
	}
	writeJSON(w, status, result)
}

func multipartError(w http.ResponseWriter, err error) {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		importError(w, http.StatusRequestEntityTooLarge, "WORKBOOK_TOO_LARGE", "El formulario supera el límite de carga.")
		return
	}
	importError(w, http.StatusBadRequest, "INVALID_MULTIPART", "El formulario debe contener exactamente un archivo en el campo file.")
}

func importError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message, "request_id": w.Header().Get("X-Request-ID")})
}
