package analysis

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	Permission = "policy:simulate"
	maxUnits   = int64(1_000_000_000_000)
)

var (
	ErrInvalid  = errors.New("invalid analysis")
	ErrConflict = errors.New("idempotency conflict")
	ErrNotFound = errors.New("analysis job not found")
)

type Start struct {
	MaterialCodes []string `json:"material_codes"`
	HorizonMonths int      `json:"horizon_months"`
	Iterations    int      `json:"iterations"`
	Seed          *uint64  `json:"seed"`
	Mode          string   `json:"mode,omitempty"`
}

func (s *Start) Validate() error {
	if s.Mode == "" {
		s.Mode = "OPERATING"
	}
	if len(s.MaterialCodes) < 1 || len(s.MaterialCodes) > 100 || s.HorizonMonths < 1 || s.HorizonMonths > 24 ||
		s.Iterations < 1 || s.Iterations > 1000 || s.Seed == nil || *s.Seed > 2147483647 || s.Mode != "OPERATING" {
		return ErrInvalid
	}
	slices.Sort(s.MaterialCodes)
	for i, code := range s.MaterialCodes {
		if code == "" || len(code) > 80 || strings.TrimSpace(code) != code || strings.ContainsRune(code, 0) || (i > 0 && code == s.MaterialCodes[i-1]) {
			return ErrInvalid
		}
	}
	return nil
}

type Accepted struct {
	ID        string    `json:"job_id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type Job struct {
	Parameters json.RawMessage `json:"parameters"`
	Accepted
	StartedAt   *time.Time      `json:"started_at"`
	CompletedAt *time.Time      `json:"completed_at"`
	Version     int             `json:"version"`
	Indicators  json.RawMessage `json:"indicators"`
	AsOf        *string         `json:"as_of"`
	Result      json.RawMessage `json:"result"`
	Error       json.RawMessage `json:"error"`
}

type correlation struct {
	SchemaVersion string `json:"schema_version"`
	RunID         string `json:"run_id"`
	AsOf          string `json:"as_of"`
	Seed          uint64 `json:"seed"`
	HorizonMonths int    `json:"horizon_months"`
	Iterations    int    `json:"iterations"`
	Mode          string `json:"mode"`
	Hash          string `json:"snapshot_hash,omitempty"`
}

type snapshot struct {
	correlation
	ResourceState json.RawMessage `json:"-"`
	Materials     []material      `json:"materials"`
	Orders        []order         `json:"orders"`
	Plans         []plan          `json:"plans"`
}

type material struct {
	Code       string  `json:"code"`
	Class      string  `json:"material_class"`
	Family     *string `json:"family,omitempty"`
	Supplier   *string `json:"supplier,omitempty"`
	New        bool    `json:"new"`
	Installed  int64   `json:"installed"`
	Consumed36 int64   `json:"consumed36"`
	LeadDays   int     `json:"lead_days"`
	Years      int     `json:"years"`
	Stock      int64   `json:"stock"`
	Cost       *string `json:"unit_cost,omitempty"`
	History    []month `json:"history"`
}

type month struct {
	Month       string `json:"month"`
	Demand      int64  `json:"demand"`
	Consumption *int64 `json:"consumption"`
}

type order struct {
	ID       string  `json:"order_id"`
	Code     string  `json:"material_code"`
	Supplier string  `json:"supplier"`
	Issued   string  `json:"issued_on"`
	Promised string  `json:"promised_on"`
	Received *string `json:"received_on,omitempty"`
	Quantity int64   `json:"quantity"`
}

type plan struct {
	ID          string  `json:"plan_id"`
	Code        string  `json:"material_code"`
	Quantity    int64   `json:"quantity"`
	Needed      string  `json:"needed_on"`
	Cancelled   bool    `json:"cancelled"`
	LinkedOrder *string `json:"linked_order_id,omitempty"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func scopedID(id, code string) string {
	data, _ := json.Marshal([2]string{id, code})
	return digest(data)
}
