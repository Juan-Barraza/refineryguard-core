package inventory

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type Viewer struct {
	ID, Role string
	Monitor  bool
}

func (o Overview) Tasks(ctx context.Context, page, size int64, v Viewer, status []string) (json.RawMessage, error) {
	return o.page(ctx, page, size, `
        SELECT COALESCE(due_on::text,'9999-12-31')||':'||id::text AS ordering,to_jsonb(t) AS item
        FROM core.visible_tasks($3::text::uuid,$4,$5) t
        WHERE cardinality($6::text[])=0 OR status=ANY($6)
    `, v.ID, v.Role, v.Monitor, status)
}

func (o Overview) Alerts(ctx context.Context, page, size int64, v Viewer, kind string, unread bool) (json.RawMessage, error) {
	return o.page(ctx, page, size, `
        SELECT row_number() OVER (ORDER BY created_at DESC,id) AS ordering,to_jsonb(a) AS item
        FROM core.visible_alerts($3::text::uuid,$4,$5) a
        WHERE ($6='' OR type=$6) AND (NOT $7 OR read_at IS NULL)
    `, v.ID, v.Role, v.Monitor, kind, unread)
}

const ReservationJSON = `jsonb_build_object('id',r.id,'material_code',r.material_code,'plan_id',r.plan_id,
    'quantity',r.quantity,'status',r.status,'reserved_at',r.reserved_at,'movement_id',r.movement_id)`

func (o Overview) Reservations(ctx context.Context, page, size int64, plan string, status []string) (json.RawMessage, error) {
	var exists bool
	if err := o.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM core.plans WHERE id=$1)`, plan).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, pgx.ErrNoRows
	}
	return o.page(ctx, page, size, `
        SELECT row_number() OVER (ORDER BY r.reserved_at DESC,r.id) AS ordering,
          `+ReservationJSON+` || jsonb_build_object('plan_version',p.version) AS item
        FROM core.inventory_reservations r JOIN core.plans p ON p.id=r.plan_id
        WHERE r.plan_id=$3 AND (cardinality($4::text[])=0 OR r.status=ANY($4))
    `, plan, status)
}
