package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

type PlanItem struct {
	Code     string   `json:"material_code"`
	Quantity Quantity `json:"quantity"`
}

type PlanChange struct {
	Reason  string     `json:"reason,omitempty"`
	Version int        `json:"expected_version,omitempty"`
	Planned *string    `json:"planned_on,omitempty"`
	Needed  *string    `json:"needed_on,omitempty"`
	State   *string    `json:"status,omitempty"`
	Items   []PlanItem `json:"items,omitempty"`
}

func (p PlanChange) valid(creating bool) bool {
	if creating {
		if p.Version != 0 || p.Planned == nil || p.Needed == nil || len(p.Items) == 0 || p.State != nil {
			return false
		}
	} else if p.Version < 1 || (p.Planned == nil && p.Needed == nil && p.State == nil && p.Items == nil) {
		return false
	}
	if (p.Planned != nil && !day(*p.Planned)) || (p.Needed != nil && !day(*p.Needed)) ||
		(p.State != nil && !slices.Contains([]string{"ACTIVE", "EXECUTED", "CANCELLED"}, *p.State)) ||
		(p.Items != nil && (len(p.Items) < 1 || len(p.Items) > 100)) {
		return false
	}
	seen := map[string]bool{}
	for _, i := range p.Items {
		if !ValidID(i.Code, 80) || i.Quantity == "" || seen[i.Code] {
			return false
		}
		seen[i.Code] = true
	}
	return true
}

const planJSON = `jsonb_build_object('id',p.id,'planned_on',p.planned_on,'needed_on',p.needed_on,
	'status',p.status,'version',p.version,'executed_on',p.executed_on,'cancelled_on',p.cancelled_on,
	'items',COALESCE((SELECT jsonb_agg(jsonb_build_object('material_code',i.material_code,'quantity',i.quantity)
	ORDER BY i.material_code) FROM core.plan_items i WHERE i.plan_id=p.id),'[]'::jsonb))`

func (s Store) Plan(ctx context.Context, actor Actor, key, id string, input PlanChange) (json.RawMessage, error) {
	creating := id == ""
	if !input.valid(creating) || (input.Reason != "" && !validReason(input.Reason)) {
		return nil, ErrInvalid
	}
	return s.write(ctx, actor, key, "plan:"+id, input, func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
		var before json.RawMessage
		var planned, needed, state string
		var version int
		var today string
		if err := tx.QueryRow(ctx, `SELECT ((now() AT TIME ZONE 'America/Bogota')::date)::text`).Scan(&today); err != nil {
			return nil, err
		}
		if creating {
			planned, needed, state = *input.Planned, *input.Needed, "ACTIVE"
			if needed < planned || planned > today {
				return nil, ErrInvalid
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO core.plans(id,planned_on,needed_on,status)
				VALUES(gen_random_uuid()::text,$1::text::date,$2::text::date,'ACTIVE') RETURNING id,version
			`, planned, needed).Scan(&id, &version); err != nil {
				return nil, err
			}
		} else {
			err := tx.QueryRow(ctx, `SELECT p.planned_on::text,p.needed_on::text,p.status,p.version,`+planJSON+
				` FROM core.plans p WHERE p.id=$1 FOR UPDATE OF p`, id).Scan(&planned, &needed, &state, &version, &before)
			if err != nil {
				return nil, err
			}
			if state != "ACTIVE" || version != input.Version {
				return nil, ErrConflict
			}
			if input.Planned != nil {
				planned = *input.Planned
			}
			if input.Needed != nil {
				needed = *input.Needed
			}
			if input.State != nil {
				state = *input.State
			}
			if needed < planned || planned > today {
				return nil, ErrInvalid
			}
			if input.Items != nil {
				var linked bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM core.purchase_order_items WHERE plan_id=$1)
					OR EXISTS(SELECT 1 FROM core.inventory_reservations WHERE plan_id=$1)`, id).Scan(&linked); err != nil {
					return nil, err
				}
				if linked {
					return nil, fmt.Errorf("%w: el plan ya tiene compras o reservas vinculadas", ErrConflict)
				}
				if _, err := tx.Exec(ctx, `DELETE FROM core.plan_items WHERE plan_id=$1`, id); err != nil {
					return nil, err
				}
			}
			if state == "CANCELLED" {
				if _, err := tx.Exec(ctx, `WITH released AS (
                    UPDATE core.inventory_reservations SET status='RELEASED' WHERE plan_id=$1 AND status='ACTIVE' RETURNING *
                )
                INSERT INTO core.audit_events(actor_id,action,resource_type,resource_id,reason,version,before_state,after_state)
                SELECT $2,'release','reservation',id::text,'Plan cancelado',$3,
                    to_jsonb(r)||jsonb_build_object('status','ACTIVE'),to_jsonb(r)
                FROM released r`, id, actor.ID, version+1); err != nil {
					return nil, err
				}
			}
			if state == "EXECUTED" {
				var reserved bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM core.inventory_reservations WHERE plan_id=$1 AND status='ACTIVE')`, id).Scan(&reserved); err != nil {
					return nil, err
				}
				if reserved {
					return nil, fmt.Errorf("%w: el plan aún tiene reservas activas", ErrConflict)
				}
			}
			if err := tx.QueryRow(ctx, `
				UPDATE core.plans SET planned_on=$2::text::date,needed_on=$3::text::date,status=$4::varchar,
					executed_on=CASE WHEN $4::varchar='EXECUTED' THEN $5::text::date END,
					cancelled_on=CASE WHEN $4::varchar='CANCELLED' THEN $5::text::date END,
					version=version+1,updated_at=now()
				WHERE id=$1 RETURNING version
			`, id, planned, needed, state, today).Scan(&version); err != nil {
				return nil, err
			}
		}
		for _, item := range input.Items {
			if _, err := tx.Exec(ctx, `INSERT INTO core.plan_items(plan_id,material_code,quantity) VALUES($1,$2,$3::text::numeric)`, id, item.Code, string(item.Quantity)); err != nil {
				return nil, err
			}
		}
		var after json.RawMessage
		if err := tx.QueryRow(ctx, `SELECT `+planJSON+` FROM core.plans p WHERE p.id=$1`, id).Scan(&after); err != nil {
			return nil, err
		}
		action := "update"
		if creating {
			action = "create"
		}
		return after, audit(ctx, tx, actor, action, "plan", id, input.Reason, version, before, after)
	})
}
