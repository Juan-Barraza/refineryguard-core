package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
	"github.com/Juan-Barraza/refineryguard-core/internal/operations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Overview struct{ Store inventory.Overview }

func viewer(r *http.Request) inventory.Viewer {
	p := r.Context().Value(sessionKey{}).(requestSession).profile
	return inventory.Viewer{ID: p.UserID, Role: p.Role, Monitor: p.Can("tasks:monitor")}
}

func (o Overview) Tasks(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, []string{"OPEN", "COMPLETED", "CANCELLED"}, func(ctx context.Context, page, size int64, _ url.Values, status []string) (json.RawMessage, error) {
		return o.Store.Tasks(ctx, page, size, viewer(r), status)
	})
}

func (o Overview) Alerts(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, nil, func(ctx context.Context, page, size int64, q url.Values, _ []string) (json.RawMessage, error) {
		kind, unread := q.Get("type"), q.Get("unread")
		if len(q["type"]) > 1 || len(q["unread"]) > 1 || !slices.Contains([]string{"", "JOB_FAILED", "PURCHASE_DELAY"}, kind) ||
			!slices.Contains([]string{"", "true", "false"}, unread) {
			return nil, errFilter
		}
		return o.Store.Alerts(ctx, page, size, viewer(r), kind, unread == "true")
	})
}

func (o Overview) Reservations(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, []string{"ACTIVE", "RELEASED", "CONSUMED"}, func(ctx context.Context, page, size int64, _ url.Values, status []string) (json.RawMessage, error) {
		id := r.PathValue("planId")
		if !operations.ValidID(id, 80) {
			return nil, errFilter
		}
		return o.Store.Reservations(ctx, page, size, id, status)
	})
}

func (o Overview) Dashboard(w http.ResponseWriter, r *http.Request) {
	o.read(w, r, func(ctx context.Context) (json.RawMessage, error) { return o.Store.Dashboard(ctx) })
}

func (o Overview) Suppliers(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, nil, func(ctx context.Context, page, size int64, q url.Values, _ []string) (json.RawMessage, error) {
		search := strings.TrimSpace(q.Get("q"))
		if len(q["q"]) > 1 || !utf8.ValidString(search) || strings.ContainsRune(search, 0) || utf8.RuneCountInString(search) > 120 {
			return nil, errFilter
		}
		return o.Store.Suppliers(ctx, page, size, search)
	})
}

func (o Overview) Plans(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, []string{"ACTIVE", "EXECUTED", "CANCELLED"}, func(ctx context.Context, page, size int64, _ url.Values, status []string) (json.RawMessage, error) {
		return o.Store.Plans(ctx, page, size, status)
	})
}

func (o Overview) Orders(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, []string{"OPEN", "PARTIALLY_RECEIVED", "RECEIVED", "CANCELLED"}, func(ctx context.Context, page, size int64, _ url.Values, status []string) (json.RawMessage, error) {
		return o.Store.Orders(ctx, page, size, status)
	})
}

func (o Overview) Recommendations(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, []string{"PROPOSED", "TECH_VALIDATED", "ADIN_APPROVED", "BUDGET_APPROVED", "EXECUTED", "REJECTED", "STALE"},
		func(ctx context.Context, page, size int64, q url.Values, status []string) (json.RawMessage, error) {
			class, priority := q.Get("class"), q.Get("priority")
			if len(q["class"]) > 1 || len(q["priority"]) > 1 ||
				(class != "" && (len(class) != 1 || !strings.Contains("ABCDE", class))) ||
				(priority != "" && !slices.Contains([]string{"CRITICAL", "HIGH", "NORMAL", "LOW"}, priority)) {
				return nil, errFilter
			}
			return o.Store.Recommendations(ctx, page, size, status, priority, class)
		})
}

func (o Overview) Recommendation(w http.ResponseWriter, r *http.Request) {
	o.read(w, r, func(ctx context.Context) (json.RawMessage, error) {
		id := r.PathValue("recommendationId")
		var uuid pgtype.UUID
		if len(id) != 36 || uuid.Scan(id) != nil {
			return nil, pgx.ErrNoRows
		}
		return o.Store.Recommendation(ctx, id)
	})
}

var errFilter = errors.New("invalid filter")

func (o Overview) page(w http.ResponseWriter, r *http.Request, allowed []string, load func(context.Context, int64, int64, url.Values, []string) (json.RawMessage, error)) {
	o.read(w, r, func(ctx context.Context) (json.RawMessage, error) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		page, pageOK := positiveParam(q, "page", 1, 2147483647)
		size, sizeOK := positiveParam(q, "page_size", 25, 100)
		if err != nil || !pageOK || !sizeOK {
			return nil, errFilter
		}
		status := q["status"]
		for _, value := range status {
			if !slices.Contains(allowed, value) {
				return nil, errFilter
			}
		}
		if status == nil {
			status = []string{}
		}
		return load(ctx, page, size, q, status)
	})
}

func (o Overview) read(w http.ResponseWriter, r *http.Request, load func(context.Context) (json.RawMessage, error)) {
	if o.Store.DB == nil {
		writeError(w, 503, "DATA_UNAVAILABLE", "La consulta no está disponible.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result, err := load(ctx)
	switch {
	case errors.Is(err, errFilter):
		writeError(w, 422, "INVALID_FILTER", "Revisa los filtros y la paginación.", nil)
	case errors.Is(err, pgx.ErrNoRows):
		if r.PathValue("planId") != "" {
			writeError(w, 404, "PLAN_NOT_FOUND", "No se encontró el plan.", nil)
			return
		}
		writeError(w, 404, "RECOMMENDATION_NOT_FOUND", "No se encontró la recomendación.", nil)
	case err != nil:
		writeError(w, 503, "DATA_UNAVAILABLE", "La consulta no está disponible.", err)
	default:
		writeJSON(w, 200, result)
	}
}

func (o Overview) Movements(w http.ResponseWriter, r *http.Request) {
	o.page(w, r, nil, func(ctx context.Context, page, size int64, _ url.Values, _ []string) (json.RawMessage, error) {
		return o.Store.Movements(ctx, page, size)
	})
}
