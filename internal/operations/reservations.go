package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
	"github.com/jackc/pgx/v5"
)

type ReservationChange struct {
	Version  int      `json:"expected_version"`
	Reason   string   `json:"reason"`
	Code     string   `json:"material_code,omitempty"`
	Quantity Quantity `json:"quantity,omitempty"`
}

func (s Store) Reservation(ctx context.Context, actor Actor, key, plan, id, action string, input ReservationChange) (json.RawMessage, error) {
	if input.Version < 1 || !validReason(input.Reason) {
		return nil, ErrInvalid
	}
	switch action {
	case "reserve":
		if !ValidID(input.Code, 80) || input.Quantity == "" {
			return nil, ErrInvalid
		}
	case "release", "consume":
		if input.Code != "" || input.Quantity != "" || !ValidUUID(id) {
			return nil, ErrInvalid
		}
	default:
		return nil, ErrInvalid
	}
	return s.write(ctx, actor, key, action+":"+plan+":"+id, input, func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
		var version int
		var state string
		if err := tx.QueryRow(ctx, `SELECT version,status FROM core.plans WHERE id=$1 FOR UPDATE`, plan).Scan(&version, &state); err != nil {
			return nil, err
		}
		if state != "ACTIVE" || version != input.Version {
			return nil, ErrConflict
		}

		var before, after json.RawMessage
		code, qty := input.Code, string(input.Quantity)
		if action != "reserve" {
			err := tx.QueryRow(ctx, `SELECT r.material_code,r.quantity::text,r.status,`+inventory.ReservationJSON+`
                FROM core.inventory_reservations r WHERE r.plan_id=$1 AND r.id=$2::text::uuid FOR UPDATE`, plan, id).Scan(&code, &qty, &state, &before)
			if err != nil {
				return nil, err
			}
			if state != "ACTIVE" {
				return nil, ErrConflict
			}
		}
		if err := lockMaterial(ctx, tx, code); err != nil {
			return nil, err
		}
		switch action {
		case "reserve":
			// Serialize with movements and reservations on other plans. Transit is never reservable.
			err := tx.QueryRow(ctx, `
                INSERT INTO core.inventory_reservations(material_code,plan_id,warehouse_id,quantity,status)
                SELECT i.material_code,i.plan_id,w.id,$3::text::numeric,'ACTIVE'
                FROM core.plan_items i JOIN core.inventory_balances b ON b.material_code=i.material_code
                JOIN core.warehouses w ON w.id=b.warehouse_id AND w.code='MAIN'
                WHERE i.plan_id=$1 AND i.material_code=$2
                AND i.quantity >= $3::text::numeric + COALESCE((
                    SELECT sum(quantity) FROM core.inventory_reservations
                    WHERE plan_id=$1 AND material_code=$2 AND status IN ('ACTIVE','CONSUMED')),0)
                AND b.physical_qty >= $3::text::numeric + COALESCE((
                    SELECT sum(quantity) FROM core.inventory_reservations
                    WHERE warehouse_id=w.id AND material_code=$2 AND status='ACTIVE'),0)
                RETURNING id::text
            `, plan, code, qty).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, fmt.Errorf("%w: revisa el material, la necesidad del plan y el stock disponible", ErrConflict)
			}
			if err != nil {
				return nil, err
			}
		case "release", "consume":
			next := "RELEASED"
			if action == "consume" {
				next = "CONSUMED"
			}
			if _, err := tx.Exec(ctx, `UPDATE core.inventory_reservations SET status=$2 WHERE id=$1::text::uuid`, id, next); err != nil {
				return nil, err
			}
			if action == "consume" {
				movement, err := recordStock(ctx, tx, actor, key, Movement{Code: code, Quantity: Quantity(qty), Type: "CONSUMPTION", At: time.Now().UTC(), Reason: input.Reason}, "-")
				if err != nil {
					return nil, err
				}
				if _, err = tx.Exec(ctx, `UPDATE core.inventory_reservations SET movement_id=($2::jsonb->>'id')::uuid WHERE id=$1::text::uuid`, id, string(movement)); err != nil {
					return nil, err
				}
			}
		}
		if err := tx.QueryRow(ctx, `UPDATE core.plans SET version=version+1,updated_at=now() WHERE id=$1 RETURNING version`, plan).Scan(&version); err != nil {
			return nil, err
		}
		if err := tx.QueryRow(ctx, `SELECT `+inventory.ReservationJSON+` || jsonb_build_object('plan_version',$2::int)
            FROM core.inventory_reservations r WHERE id=$1::text::uuid`, id, version).Scan(&after); err != nil {
			return nil, err
		}
		return after, audit(ctx, tx, actor, action, "reservation", id, input.Reason, version, before, after)
	})
}
