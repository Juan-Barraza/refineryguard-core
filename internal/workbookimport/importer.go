package workbookimport

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	importerVersion = "1.1.0"
	MaxWorkbookSize = 32 << 20
)

var ErrTooLarge = errors.New("el Excel supera 32 MiB comprimidos")

//go:embed import.sql
var importSQL string

type Result struct {
	Status          string         `json:"status"`
	BatchID         string         `json:"batch_id,omitempty"`
	SHA256          string         `json:"sha256"`
	Counts          map[string]int `json:"counts"`
	PoliciesChecked int            `json:"abc_policies_checked"`
}

type ValidateOptions struct {
	MappingPath  string
	AllowPartial bool
}

// Prepared holds a validated workbook and its digest. Creating it does not write to PostgreSQL.
type Prepared struct {
	sourceName string
	workbook   workbook
	report     Result
	partial    bool
}

func Validate(source io.Reader, name string, options ValidateOptions) (*Prepared, error) {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if !strings.EqualFold(path.Ext(name), ".xlsx") {
		return nil, fmt.Errorf("indica un archivo .xlsx")
	}
	data, err := io.ReadAll(io.LimitReader(source, MaxWorkbookSize+1))
	if err != nil {
		return nil, fmt.Errorf("leer Excel: %w", err)
	}
	if len(data) > MaxWorkbookSize {
		return nil, ErrTooLarge
	}
	hash := sha256.Sum256(data)
	mapping, err := loadMapping(options.MappingPath)
	if err != nil {
		return nil, err
	}
	w, err := readWorkbook(data, mapping, options.AllowPartial)
	if err != nil {
		return nil, err
	}
	policies, err := validate(w, options.AllowPartial)
	if err != nil {
		return nil, err
	}
	return &Prepared{
		sourceName: name,
		workbook:   w,
		report:     Result{Status: "validated", SHA256: hex.EncodeToString(hash[:]), Counts: w.counts(), PoliciesChecked: policies},
		partial:    options.AllowPartial,
	}, nil
}

func (p *Prepared) Result() Result { return p.report }

func (p *Prepared) Import(ctx context.Context, databaseURL string) (Result, error) {
	if p.partial {
		return Result{}, fmt.Errorf("una validación parcial no se puede importar")
	}
	if strings.TrimSpace(databaseURL) == "" {
		return Result{}, fmt.Errorf("define la conexión a PostgreSQL para importar")
	}
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return Result{}, fmt.Errorf("la conexión no tiene un formato PostgreSQL válido")
	}
	db, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return Result{}, fmt.Errorf("conectar a PostgreSQL: %w", err)
	}
	defer db.Close(context.Background())
	report := p.report
	if err := persist(ctx, db, p.workbook, p.sourceName, &report); err != nil {
		return Result{}, err
	}
	return report, nil
}
