package operations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ DB *pgxpool.Pool }

type Actor struct {
	ID, Role string
}

var (
	ErrInvalid     = errors.New("datos inválidos para la operación")
	ErrUnavailable = errors.New("el servicio no está disponible")
	ErrConflict    = errors.New("conflicto de estado o versión")
	ErrStale       = errors.New("el stock o la política ya no corresponden al análisis")
	ErrForbidden   = errors.New("el rol no puede realizar esta operación")
	ErrNotFound    = errors.New("recurso no encontrado")
)

type Quantity json.Number

var numericUnits = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,13})(?:\.[0-9]{1,6})?$`)

func (q *Quantity) UnmarshalJSON(raw []byte) error {
	if !numericUnits.Match(raw) || strings.Trim(strings.Trim(string(raw), "0"), ".") == "" {
		return ErrInvalid
	}
	*q = Quantity(raw)
	return nil
}

func (q Quantity) MarshalJSON() ([]byte, error) {
	if q == "" {
		return []byte("null"), nil
	}
	return []byte(q), nil
}

func ValidID(value string, max int) bool {
	return value != "" && strings.TrimSpace(value) == value && utf8.ValidString(value) &&
		utf8.RuneCountInString(value) <= max && !strings.ContainsRune(value, 0)
}

func ValidUUID(value string) bool {
	var uuid pgtype.UUID
	return len(value) == 36 && uuid.Scan(value) == nil
}

func operationID(actor, kind, key string) string {
	hash := sha256.Sum256([]byte(actor + "\x00" + kind + "\x00" + key))
	return hex.EncodeToString(hash[:])
}

func validReason(value string) bool {
	return strings.TrimSpace(value) != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= 2000 &&
		!strings.ContainsRune(value, 0)
}

func day(value string) bool {
	_, err := time.Parse(time.DateOnly, value)
	return err == nil && value[:4] != "0000"
}

func businessDay(ctx context.Context, tx pgx.Tx, at time.Time) (string, error) {
	var date string
	err := tx.QueryRow(ctx, `SELECT (($1::timestamptz AT TIME ZONE 'America/Bogota')::date)::text`, at).Scan(&date)
	return date, err
}

type mutation func(context.Context, pgx.Tx) (json.RawMessage, error)

func (s Store) write(ctx context.Context, actor Actor, key, operation string, body any, apply mutation) (json.RawMessage, error) {
	var response json.RawMessage
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if key != "" {
			data, err := json.Marshal(body)
			if err != nil {
				return err
			}
			hash := sha256.Sum256(append([]byte(operation+"\x00"), data...))
			fingerprint := hex.EncodeToString(hash[:])
			result, err := tx.Exec(ctx, `
				INSERT INTO core.operation_requests(actor_id,key,fingerprint) VALUES ($1::text::uuid,$2,$3)
				ON CONFLICT DO NOTHING`, actor.ID, key, fingerprint)
			if err != nil {
				return err
			}
			if result.RowsAffected() == 0 {
				var previous string
				if err := tx.QueryRow(ctx, `SELECT fingerprint,response FROM core.operation_requests WHERE actor_id=$1::text::uuid AND key=$2`, actor.ID, key).Scan(&previous, &response); err != nil {
					return err
				}
				if previous != fingerprint {
					return fmt.Errorf("%w: Idempotency-Key ya utilizada", ErrConflict)
				}
				return nil
			}
		}
		var err error
		response, err = apply(ctx, tx)
		if err != nil {
			return err
		}
		if key == "" {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE core.operation_requests SET response=$3::jsonb WHERE actor_id=$1::text::uuid AND key=$2`, actor.ID, key, string(response))
		return err
	})
	return response, translate(err)
}

func translate(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505", "40001", "40P01":
			return ErrConflict
		case "23503", "23514", "22003", "22001", "22007":
			return ErrInvalid
		}
	}
	return err
}

func audit(ctx context.Context, tx pgx.Tx, actor Actor, action, kind, id, reason string, version int, before, after json.RawMessage) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO core.audit_events(actor_id,action,resource_type,resource_id,reason,version,before_state,after_state)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,NULLIF($7,'')::jsonb,NULLIF($8,'')::jsonb)
	`, actor.ID, action, kind, id, reason, version, string(before), string(after))
	return err
}

// All operational stock and policy checks serialize on the same material row.
func lockMaterial(ctx context.Context, tx pgx.Tx, code string) error {
	var locked string
	return tx.QueryRow(ctx, `SELECT code FROM core.materials WHERE code=$1 FOR UPDATE`, code).Scan(&locked)
}
