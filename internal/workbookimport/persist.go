package workbookimport

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func persist(ctx context.Context, db *pgx.Conn, w workbook, sourceName string, report *Result) error {
	payload, err := json.Marshal(w)
	if err != nil {
		return err
	}
	counts, err := json.Marshal(report.Counts)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// Serialize workbook imports, including concurrent attempts with the same digest.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(41987, 2)"); err != nil {
			return err
		}
		var migrated bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM core.schema_migrations WHERE version='0003')").Scan(&migrated); err != nil {
			return fmt.Errorf("verificar migraciones hasta 0003: %w", err)
		}
		if !migrated {
			return fmt.Errorf("aplica migrations/0003_workbook_source_values.sql antes de importar")
		}
		err := tx.QueryRow(ctx, "SELECT id::text FROM core.import_batches WHERE source_sha256=$1", report.SHA256).Scan(&report.BatchID)
		switch err {
		case nil:
			report.Status = "already_imported"
			return nil
		case pgx.ErrNoRows:
		default:
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE import_payload (
			data jsonb NOT NULL, as_of date NOT NULL, policy_start date NOT NULL
		) ON COMMIT DROP`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_payload VALUES ($1::jsonb, $2::text::date, $3::text::date)`,
			string(payload), cutoff, policyStart); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, importSQL); err != nil {
			return fmt.Errorf("aplicar y reconciliar lote: %w", err)
		}
		if err := tx.QueryRow(ctx, `INSERT INTO core.import_batches
			(source_sha256, importer_version, source_name, as_of, policy_valid_from, row_counts)
			VALUES ($1,$2,$3,$4::text::date,$5::text::date,$6::jsonb)
			RETURNING id::text`, report.SHA256, importerVersion, sourceName, cutoff, policyStart, string(counts)).Scan(&report.BatchID); err != nil {
			return err
		}
		report.Status = "imported"
		return nil
	})
}
