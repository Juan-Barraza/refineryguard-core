package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Worker struct {
	Store            Store
	endpoint, token  string
	timeout, backoff time.Duration
	client           *http.Client
}

func NewWorker(store Store, address, token string, timeout, backoff time.Duration) (*Worker, error) {
	base, err := url.Parse(address)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" || strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("define ANALYTICS_URL y ANALYTICS_TOKEN para el worker")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/internal/v1/analyze"
	return &Worker{Store: store, endpoint: base.String(), token: token, timeout: timeout, backoff: backoff,
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		dbctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		job, err := w.Store.claim(dbctx, w.timeout+20*time.Second)
		cancel()
		if err == nil {
			w.process(ctx, job)
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Error("analysis claim failed", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

type failure struct {
	code, message string
	retry         bool
}

func (w *Worker) process(ctx context.Context, job claim) {
	requestCtx, stop := context.WithTimeout(ctx, w.timeout)
	data, results, failed := w.analyze(requestCtx, job.Wire)
	stop()
	if ctx.Err() != nil {
		return // Lease expiry lets another worker resume.
	}
	dbctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var err error
	if failed == nil {
		err = w.Store.complete(dbctx, job, data, results)
	} else {
		slog.Info("analysis attempt failed", "job_id", job.ID, "attempt", job.Attempts, "code", failed.code)
		delay := w.backoff * time.Duration(1<<(job.Attempts-1))
		err = w.Store.fail(dbctx, job, failed, delay)
	}
	if err != nil {
		slog.Error("analysis state update failed", "job_id", job.ID, "error", err)
	}
}

type materialResult struct {
	Code              string   `json:"code"`
	Action            string   `json:"action"`
	Priority          string   `json:"priority"`
	Reasons           []string `json:"reason_codes"`
	DueOn             *string  `json:"due_on"`
	RequiresTechnical bool     `json:"requires_technical"`
	Proposal          *struct {
		Quantity int64 `json:"qty"`
		PP       int64 `json:"pp"`
		SM       int64 `json:"sm"`
	} `json:"proposal"`
	Risk *struct {
		Probability *float64 `json:"p"`
	} `json:"risk"`
}

func (w *Worker) analyze(ctx context.Context, wire []byte) ([]byte, []materialResult, *failure) {
	invalid := &failure{"ANALYTICS_RESPONSE_INVALID", "Analytics devolvió una respuesta incompatible con el análisis.", false}
	var sent snapshot
	if err := json.Unmarshal(wire, &sent); err != nil || sent.Hash == "" {
		return nil, nil, &failure{"SNAPSHOT_INVALID", "El snapshot guardado es inválido.", false}
	}
	hash := sent.Hash
	sent.Hash = ""
	unsigned, err := json.Marshal(sent)
	if err != nil || digest(unsigned) != hash {
		return nil, nil, &failure{"SNAPSHOT_INVALID", "El snapshot guardado no coincide con su hash.", false}
	}
	sent.Hash = hash

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, w.endpoint, bytes.NewReader(wire))
	if err != nil {
		return nil, nil, &failure{"ANALYTICS_CONFIG", "La configuración de Analytics es inválida.", false}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+w.token)
	response, err := w.client.Do(request)
	if err != nil {
		return nil, nil, transportFailure(ctx)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return nil, nil, &failure{"ANALYTICS_UNAVAILABLE", "Analytics no está disponible para completar el análisis.", true}
	}
	if response.StatusCode != http.StatusOK {
		return nil, nil, &failure{"ANALYTICS_REJECTED", "Analytics rechazó el análisis.", false}
	}
	const maximum = 16 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maximum+1))
	if err != nil {
		return nil, nil, transportFailure(ctx)
	}
	if len(data) > maximum {
		return nil, nil, invalid
	}
	results, ok := validateResponse(sent, data)
	if !ok {
		return nil, nil, invalid
	}
	return data, results, nil
}

func transportFailure(ctx context.Context) *failure {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &failure{"ANALYTICS_TIMEOUT", "Analytics superó el tiempo de espera.", true}
	}
	return &failure{"ANALYTICS_UNAVAILABLE", "No se pudo comunicar con Analytics.", true}
}

func validateResponse(sent snapshot, data []byte) ([]materialResult, bool) {
	var fields map[string]json.RawMessage
	var received struct {
		correlation
		Results []materialResult `json:"results"`
	}
	if json.Unmarshal(data, &fields) != nil || json.Unmarshal(data, &received) != nil ||
		received.correlation != sent.correlation || len(received.Results) != len(sent.Materials) {
		return nil, false
	}
	for _, field := range []string{"schema_version", "run_id", "as_of", "seed", "horizon_months", "iterations", "mode", "snapshot_hash"} {
		if raw := fields[field]; len(raw) == 0 || string(raw) == "null" {
			return nil, false
		}
	}
	codes := make(map[string]bool, len(sent.Materials))
	for _, m := range sent.Materials {
		codes[m.Code] = true
	}
	for _, row := range received.Results {
		if !codes[row.Code] || row.Reasons == nil ||
			(row.Priority != "HIGH" && row.Priority != "MEDIUM" && row.Priority != "LOW") {
			return nil, false
		}
		delete(codes, row.Code)
		switch row.Action {
		case "BUY", "EXPEDITE", "REVIEW_POLICY", "REVIEW_PLAN", "NONE":
		default:
			return nil, false
		}
		if row.DueOn != nil {
			if _, err := time.Parse(time.DateOnly, *row.DueOn); err != nil {
				return nil, false
			}
		}
		if row.Proposal != nil && (row.Proposal.Quantity < 0 || row.Proposal.Quantity > maxUnits) {
			return nil, false
		}
		if row.Action == "REVIEW_POLICY" && (row.Proposal == nil || row.Proposal.PP < 1 || row.Proposal.SM < row.Proposal.PP || row.Proposal.SM > 2147483647) {
			return nil, false
		}
		if row.Risk != nil && row.Risk.Probability != nil && (*row.Risk.Probability < 0 || *row.Risk.Probability > 1) {
			return nil, false
		}
	}
	return received.Results, true
}
