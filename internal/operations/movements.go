package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type Movement struct {
	Code      string    `json:"material_code"`
	Type      string    `json:"movement_type"`
	Quantity  Quantity  `json:"quantity"`
	Direction *string   `json:"adjustment_direction,omitempty"`
	Order     *string   `json:"purchase_order_id,omitempty"`
	At        time.Time `json:"occurred_at"`
	Reason    string    `json:"reason"`
}

func validTime(value time.Time) bool {
	return !value.IsZero() && value.Year() > 0 && value.Year() <= 9999 && !value.After(time.Now().Add(5*time.Minute))
}

func (s Store) Move(ctx context.Context, actor Actor, key string, input Movement) (json.RawMessage, error) {
	if !ValidID(input.Code, 80) || input.Quantity == "" || !validTime(input.At) || !validReason(input.Reason) ||
		(input.Direction != nil && input.Type != "ADJUSTMENT") {
		return nil, ErrInvalid
	}
	if input.Order != nil {
		return nil, fmt.Errorf("%w: registra recepciones de OC en su endpoint de eventos", ErrInvalid)
	}
	sign := ""
	switch input.Type {
	case "RECEIPT":
	case "CONSUMPTION":
		sign = "-"
	case "ADJUSTMENT":
		if input.Direction == nil || (*input.Direction != "INCREASE" && *input.Direction != "DECREASE") {
			return nil, ErrInvalid
		}
		if *input.Direction == "DECREASE" {
			sign = "-"
		}
	default:
		return nil, ErrInvalid
	}
	return s.write(ctx, actor, key, "inventory", input, func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
		if err := lockMaterial(ctx, tx, input.Code); err != nil {
			return nil, err
		}
		payload, err := recordStock(ctx, tx, actor, key, input, sign)
		return payload, err
	})
}

func recordStock(ctx context.Context, tx pgx.Tx, actor Actor, key string, input Movement, sign string) (json.RawMessage, error) {
	date, err := businessDay(ctx, tx, input.At)
	if err != nil {
		return nil, err
	}
	var warehouse string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM core.warehouses WHERE code='MAIN'`).Scan(&warehouse); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO core.inventory_balances(material_code,warehouse_id,physical_qty,as_of)
		VALUES($1,$2::text::uuid,0,$3::text::date) ON CONFLICT DO NOTHING
	`, input.Code, warehouse, date); err != nil {
		return nil, err
	}
	var before, after string
	var version int
	if err := tx.QueryRow(ctx, `
		SELECT physical_qty::text FROM core.inventory_balances
		WHERE material_code=$1 AND warehouse_id=$2::text::uuid FOR UPDATE
	`, input.Code, warehouse).Scan(&before); err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, `
		UPDATE core.inventory_balances b
		SET physical_qty=physical_qty+$3::text::numeric,as_of=$4::text::date,version=version+1,updated_at=now()
		WHERE material_code=$1 AND warehouse_id=$2::text::uuid AND as_of<=$4::text::date
		  AND ($3::text::numeric>0 OR physical_qty+$3::text::numeric>=COALESCE((
			SELECT sum(r.quantity) FROM core.inventory_reservations r
			WHERE r.material_code=b.material_code AND r.warehouse_id=b.warehouse_id AND r.status='ACTIVE'
		  ),0))
		RETURNING physical_qty::text,version
	`, input.Code, warehouse, sign+string(input.Quantity), date).Scan(&after, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: saldo disponible insuficiente o fecha anterior al corte", ErrConflict)
	}
	if err != nil {
		return nil, err
	}
	var id string
	var payload json.RawMessage
	err = tx.QueryRow(ctx, `
		INSERT INTO core.inventory_movements AS m (material_code,warehouse_id,movement_type,quantity,adjustment_direction,
			purchase_order_id,occurred_at,reason,actor_id,idempotency_key)
		VALUES($1,$2::text::uuid,$3,$4::text::numeric,$5,$6,$7,$8,$9,$10)
		RETURNING id::text, jsonb_build_object('id',id,'material_code',m.material_code,'movement_type',m.movement_type,
			'quantity',m.quantity,'adjustment_direction',m.adjustment_direction,'purchase_order_id',m.purchase_order_id,
			'occurred_at',m.occurred_at,'reason',m.reason,'actor_id',m.actor_id,'balance_after',$11::text::numeric)
	`, input.Code, warehouse, input.Type, string(input.Quantity), input.Direction, input.Order, input.At, input.Reason, actor.ID, operationID(actor.ID, "inventory", key), after).Scan(&id, &payload)
	if err != nil {
		return nil, err
	}
	beforeBody, err := json.Marshal(map[string]json.Number{"balance_before": json.Number(before)})
	if err != nil {
		return nil, err
	}
	return payload, audit(ctx, tx, actor, "record", "inventory_movement", id, input.Reason, version, beforeBody, payload)
}
