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
	"github.com/Juan-Barraza/refineryguard-core/internal/operations"
)

type Operations struct {
	Store     operations.Store
	Assistant operations.Assistant
}

func actorOf(r *http.Request) operations.Actor {
	profile := r.Context().Value(sessionKey{}).(requestSession).profile
	return operations.Actor{ID: profile.UserID, Role: profile.Role}
}

func payload(w http.ResponseWriter, r *http.Request, body any) bool {
	format, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err == nil && (format == "application/json" || (r.Method == http.MethodPatch && format == "application/merge-patch+json")) {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(body) == nil && decoder.Decode(&struct{}{}) == io.EOF {
			return true
		}
	}
	writeError(w, 422, "INVALID_REQUEST", "Envía un cuerpo JSON válido para esta operación.", nil)
	return false
}

func idempotencyKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := r.Header.Get("Idempotency-Key")
	if len(key) >= 8 && operations.ValidID(key, 128) {
		return key, true
	}
	writeError(w, 422, "IDEMPOTENCY_KEY_REQUIRED", "Indica una Idempotency-Key de 8 a 128 caracteres.", nil)
	return "", false
}

func (h Operations) execute(w http.ResponseWriter, r *http.Request, status int, apply func(context.Context) (json.RawMessage, error)) {
	if h.Store.DB == nil {
		writeError(w, 503, "OPERATION_UNAVAILABLE", "La operación no está disponible.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	out, err := apply(ctx)
	if err != nil {
		respondOperationError(w, err)
		return
	}
	writeJSON(w, status, out)
}

func respondOperationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, operations.ErrStale):
		writeError(w, 409, "RECOMMENDATION_STALE", err.Error(), nil)
	case errors.Is(err, operations.ErrConflict):
		writeError(w, 409, "OPERATION_CONFLICT", err.Error(), nil)
	case errors.Is(err, operations.ErrNotFound):
		writeError(w, 404, "RESOURCE_NOT_FOUND", "No se encontró el recurso solicitado.", nil)
	case errors.Is(err, operations.ErrInvalid):
		writeError(w, 422, "INVALID_REQUEST", err.Error(), nil)
	case errors.Is(err, operations.ErrForbidden):
		writeError(w, 403, "PERMISSION_DENIED", err.Error(), nil)
	default:
		writeError(w, 503, "OPERATION_UNAVAILABLE", "No se pudo completar la operación.", err)
	}
}

func (h Operations) Decide(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("recommendationId")
		if !operations.ValidUUID(id) {
			respondOperationError(w, operations.ErrNotFound)
			return
		}
		var input operations.Decision
		if !payload(w, r, &input) {
			return
		}
		h.execute(w, r, 200, func(ctx context.Context) (json.RawMessage, error) {
			return h.Store.Decide(ctx, actorOf(r), strings.ToLower(id), action, input)
		})
	}
}

func (h Operations) ReadAlert(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("alertId")
	if !operations.ValidUUID(id) {
		respondOperationError(w, operations.ErrNotFound)
		return
	}
	h.execute(w, r, 200, func(ctx context.Context) (json.RawMessage, error) { return h.Store.ReadAlert(ctx, viewer(r), id) })
}

func (h Operations) Reservation(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		plan, id := r.PathValue("planId"), r.PathValue("reservationId")
		if !operations.ValidID(plan, 80) || (action != "reserve" && !operations.ValidUUID(id)) {
			respondOperationError(w, operations.ErrNotFound)
			return
		}
		key, ok := idempotencyKey(w, r)
		if !ok {
			return
		}
		var input operations.ReservationChange
		if !payload(w, r, &input) {
			return
		}
		status := 200
		if action == "reserve" {
			status = 201
		}
		h.execute(w, r, status, func(ctx context.Context) (json.RawMessage, error) {
			return h.Store.Reservation(ctx, actorOf(r), key, plan, strings.ToLower(id), action, input)
		})
	}
}

func (h Operations) Plan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("planId")
	status := 200
	var key string
	if r.Method == http.MethodPost {
		var ok bool
		if key, ok = idempotencyKey(w, r); !ok {
			return
		}
		status = 201
	} else if !operations.ValidID(id, 80) {
		respondOperationError(w, operations.ErrNotFound)
		return
	}
	var input operations.PlanChange
	if !payload(w, r, &input) {
		return
	}
	h.execute(w, r, status, func(ctx context.Context) (json.RawMessage, error) {
		return h.Store.Plan(ctx, actorOf(r), key, id, input)
	})
}

func (h Operations) Purchase(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	var input operations.CreateOrder
	if !payload(w, r, &input) {
		return
	}
	h.execute(w, r, 201, func(ctx context.Context) (json.RawMessage, error) {
		return h.Store.Order(ctx, actorOf(r), key, input)
	})
}

func (h Operations) OrderEvent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("purchaseOrderId")
	if !operations.ValidID(id, 80) {
		respondOperationError(w, operations.ErrNotFound)
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	var input operations.OrderEvent
	if !payload(w, r, &input) {
		return
	}
	h.execute(w, r, 201, func(ctx context.Context) (json.RawMessage, error) {
		return h.Store.Event(ctx, actorOf(r), key, id, input)
	})
}

func (h Operations) Movement(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	var input operations.Movement
	if !payload(w, r, &input) {
		return
	}
	h.execute(w, r, 201, func(ctx context.Context) (json.RawMessage, error) {
		return h.Store.Move(ctx, actorOf(r), key, input)
	})
}

func (h Operations) Chat(w http.ResponseWriter, r *http.Request) {
	var input operations.ChatRequest
	if !payload(w, r, &input) {
		return
	}
	if h.Store.DB == nil {
		respondOperationError(w, operations.ErrUnavailable)
		return
	}
	current := r.Context().Value(sessionKey{}).(requestSession).profile
	result, err := h.Assistant.Chat(r.Context(), input, current.Can(analysis.Permission))
	if err != nil {
		respondOperationError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
