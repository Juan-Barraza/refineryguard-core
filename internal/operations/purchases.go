package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type OrderLine struct {
	Code           string   `json:"material_code"`
	Quantity       Quantity `json:"quantity_ordered"`
	Price          *int64   `json:"unit_price_cop"`
	Recommendation string   `json:"recommendation_id"`
	Plan           *string  `json:"plan_id,omitempty"`
	LeadDays       *int     `json:"nominal_lead_days,omitempty"`
}

type CreateOrder struct {
	ID       string      `json:"id"`
	Supplier string      `json:"supplier_id"`
	Issued   string      `json:"issued_on"`
	Promised string      `json:"promised_on"`
	Items    []OrderLine `json:"items"`
}

func (o CreateOrder) valid() bool {
	if !ValidID(o.ID, 80) || !ValidID(o.Supplier, 80) || !day(o.Issued) || !day(o.Promised) ||
		o.Issued > o.Promised || len(o.Items) < 1 || len(o.Items) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, i := range o.Items {
		if !ValidID(i.Code, 80) || i.Quantity == "" || i.Price == nil || *i.Price < 0 || *i.Price > 99999999999999 ||
			!ValidUUID(i.Recommendation) || seen[i.Recommendation] ||
			(i.Plan != nil && !ValidID(*i.Plan, 80)) || (i.LeadDays != nil && (*i.LeadDays < 1 || *i.LeadDays > 3650)) {
			return false
		}
		seen[i.Recommendation] = true
	}
	return true
}

const orderJSON = `jsonb_build_object('id',o.id,'supplier_id',o.supplier_id,'issued_on',o.issued_on,
	'promised_on',o.promised_on,'revised_eta',o.revised_eta,'received_on',o.received_on,'status',o.status,'version',o.version,
	'items',COALESCE((SELECT jsonb_agg(jsonb_build_object('line_no',i.line_no,'material_code',i.material_code,
		'quantity_ordered',i.quantity_ordered,'quantity_received',i.quantity_received,'unit_price_cop',i.unit_price_cop,
		'plan_id',i.plan_id,'nominal_lead_days',i.nominal_lead_days,'recommendation_id',i.recommendation_id) ORDER BY i.line_no)
		FROM core.purchase_order_items i WHERE i.purchase_order_id=o.id),'[]'::jsonb),
	'events',COALESCE((SELECT jsonb_agg(e.payload || jsonb_build_object('id',e.id,'event_type',e.event_type,
		'occurred_at',e.occurred_at,'reason',e.reason,'actor_id',e.actor_id,'version',COALESCE((e.payload->>'version')::int,1))
		ORDER BY e.occurred_at,e.id) FROM core.purchase_order_events e WHERE e.purchase_order_id=o.id),'[]'::jsonb))`

func (s Store) Order(ctx context.Context, actor Actor, key string, input CreateOrder) (json.RawMessage, error) {
	if !input.valid() {
		return nil, ErrInvalid
	}
	return s.write(ctx, actor, key, "purchase-order", input, func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
		var today, status string
		err := tx.QueryRow(ctx, `SELECT status,((now() AT TIME ZONE 'America/Bogota')::date)::text
			FROM core.suppliers WHERE id=$1 FOR SHARE`, input.Supplier).Scan(&status, &today)
		if err != nil {
			return nil, err
		}
		if status != "APPROVED" || input.Issued > today {
			return nil, ErrInvalid
		}
		codes := make([]string, 0, len(input.Items))
		for _, line := range input.Items {
			codes = append(codes, line.Code)
		}
		slices.Sort(codes)
		for _, code := range slices.Compact(codes) {
			if err := lockMaterial(ctx, tx, code); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO core.purchase_orders(id,supplier_id,issued_on,promised_on,status,origin)
			VALUES($1,$2,$3::text::date,$4::text::date,'OPEN','CORE')
		`, input.ID, input.Supplier, input.Issued, input.Promised); err != nil {
			return nil, err
		}
		for index, line := range input.Items {
			if err := addOrderLine(ctx, tx, actor, input, line, index+1); err != nil {
				return nil, err
			}
		}
		var after json.RawMessage
		if err := tx.QueryRow(ctx, `SELECT `+orderJSON+` FROM core.purchase_orders o WHERE o.id=$1`, input.ID).Scan(&after); err != nil {
			return nil, err
		}
		return after, audit(ctx, tx, actor, "issue", "purchase_order", input.ID, "", 1, nil, after)
	})
}

func addOrderLine(ctx context.Context, tx pgx.Tx, actor Actor, o CreateOrder, i OrderLine, number int) error {
	r, err := readRecommendation(ctx, tx, i.Recommendation)
	if err != nil {
		return recommendationMissing(err)
	}
	if r.Material != i.Code || r.Action != "BUY" || !r.NeedsBudget || r.State != "BUDGET_APPROVED" {
		return fmt.Errorf("%w: la línea requiere una recomendación de compra con presupuesto aprobado", ErrConflict)
	}
	if !r.Fresh {
		return ErrStale
	}
	var amountOK, qualified, qualifiedTechnical bool
	err = tx.QueryRow(ctx, `
		SELECT r.quantity=$2::text::numeric AND COALESCE(r.budget_unit_cost_cop >= $4::bigint,false),
		       EXISTS(SELECT 1 FROM core.material_suppliers WHERE material_code=r.material_code AND supplier_id=$3 AND is_qualified IS TRUE),
		       EXISTS(SELECT 1 FROM core.recommendation_approvals a JOIN core.roles role ON role.id=a.role_id
		              WHERE a.recommendation_id=r.id AND a.decision='APPROVED' AND role.code='ENGINEERING')
		FROM core.recommendations r WHERE id=$1::text::uuid
	`, r.ID, string(i.Quantity), o.Supplier, *i.Price).Scan(&amountOK, &qualified, &qualifiedTechnical)
	if err != nil {
		return err
	}
	if !amountOK || (!qualified && !qualifiedTechnical) {
		return fmt.Errorf("%w: verifica cantidad, tope unitario aprobado y homologación o validación técnica del proveedor", ErrConflict)
	}
	if i.Plan != nil {
		var plan string
		err := tx.QueryRow(ctx, `
			SELECT p.id FROM core.plans p JOIN core.plan_items i ON i.plan_id=p.id
			WHERE p.id=$1 AND i.material_code=$2 AND p.status='ACTIVE' FOR SHARE OF p
		`, *i.Plan, i.Code).Scan(&plan)
		if err != nil {
			return fmt.Errorf("%w: el material no pertenece a un plan activo", translate(err))
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO core.purchase_order_items(purchase_order_id,line_no,material_code,quantity_ordered,unit_price_cop,
			plan_id,nominal_lead_days,recommendation_id)
		VALUES($1,$2,$3,$4::text::numeric,$5::bigint,$6,$7,$8::text::uuid)
	`, o.ID, number, i.Code, string(i.Quantity), *i.Price, i.Plan, i.LeadDays, r.ID); err != nil {
		return err
	}
	after, err := setRecommendation(ctx, tx, r.ID, "EXECUTED")
	if err != nil {
		return err
	}
	return audit(ctx, tx, actor, "execute_purchase", "recommendation", r.ID, o.ID, r.Version+1, r.JSON, after)
}

type Receipt struct {
	Line     int      `json:"line_no"`
	Quantity Quantity `json:"quantity_received"`
}

type OrderEvent struct {
	Type     string    `json:"event_type"`
	Version  int       `json:"expected_version"`
	At       time.Time `json:"occurred_at"`
	ETA      *string   `json:"revised_eta,omitempty"`
	Receipts []Receipt `json:"line_receipts,omitempty"`
	Reason   string    `json:"reason"`
}

func (e OrderEvent) valid() bool {
	if e.Version < 1 || !validTime(e.At) || !validReason(e.Reason) || len(e.Receipts) > 100 {
		return false
	}
	switch e.Type {
	case "PROMISE_REVISED":
		return e.ETA != nil && day(*e.ETA) && len(e.Receipts) == 0
	case "DELAY_REPORTED":
		return e.ETA == nil && len(e.Receipts) == 0
	case "RECEIPT_RECORDED":
		if e.ETA != nil || len(e.Receipts) == 0 {
			return false
		}
		lines := map[int]bool{}
		for _, i := range e.Receipts {
			if i.Line < 1 || i.Quantity == "" || lines[i.Line] {
				return false
			}
			lines[i.Line] = true
		}
		return true
	}
	return false
}

func (s Store) Event(ctx context.Context, actor Actor, key, id string, input OrderEvent) (json.RawMessage, error) {
	if !input.valid() {
		return nil, ErrInvalid
	}
	if (input.Type == "RECEIPT_RECORDED" && actor.Role != "WAREHOUSE") || (input.Type != "RECEIPT_RECORDED" && actor.Role != "PROCUREMENT") {
		return nil, ErrForbidden
	}
	return s.write(ctx, actor, key, "purchase-event:"+id, input, func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
		var state, issued string
		var version int
		var before json.RawMessage
		err := tx.QueryRow(ctx, `SELECT o.status,o.version,o.issued_on::text,`+orderJSON+`
			FROM core.purchase_orders o WHERE o.id=$1 FOR UPDATE OF o`, id).Scan(&state, &version, &issued, &before)
		if err != nil {
			return nil, err
		}
		if version != input.Version || (state != "OPEN" && state != "PARTIALLY_RECEIVED") {
			return nil, ErrConflict
		}
		date, err := businessDay(ctx, tx, input.At)
		if err != nil {
			return nil, err
		}
		if date < issued || (input.ETA != nil && *input.ETA < issued) {
			return nil, ErrInvalid
		}
		var newest *time.Time
		if err := tx.QueryRow(ctx, `SELECT max(occurred_at) FROM core.purchase_order_events WHERE purchase_order_id=$1`, id).Scan(&newest); err != nil {
			return nil, err
		}
		if newest != nil && input.At.Before(*newest) {
			return nil, fmt.Errorf("%w: el evento es anterior al último hito", ErrConflict)
		}

		var event string
		if err := tx.QueryRow(ctx, `
			INSERT INTO core.purchase_order_events(purchase_order_id,event_type,occurred_at,reason,actor_id)
			VALUES($1,$2,$3,$4,$5) RETURNING id::text
		`, id, input.Type, input.At, input.Reason, actor.ID).Scan(&event); err != nil {
			return nil, err
		}

		payload := map[string]any{"version": version + 1}
		switch input.Type {
		case "PROMISE_REVISED":
			payload["revised_eta"] = input.ETA
			if _, err := tx.Exec(ctx, `UPDATE core.purchase_orders SET revised_eta=$2::text::date WHERE id=$1`, id, *input.ETA); err != nil {
				return nil, err
			}
		case "DELAY_REPORTED":
			if err := reportDelay(ctx, tx, id, event, input, date); err != nil {
				return nil, err
			}
		case "RECEIPT_RECORDED":
			balances, err := recordReceipts(ctx, tx, actor, id, event, date, input)
			if err != nil {
				return nil, err
			}
			payload["line_receipts"], payload["balances"] = input.Receipts, balances
		}
		if _, err := tx.Exec(ctx, `UPDATE core.purchase_orders SET version=version+1,updated_at=now() WHERE id=$1`, id); err != nil {
			return nil, err
		}
		fields, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		var result, after json.RawMessage
		err = tx.QueryRow(ctx, `
			UPDATE core.purchase_order_events e SET payload=$2::jsonb WHERE id=$1::text::uuid
			RETURNING payload || jsonb_build_object('id',id,'event_type',event_type,'occurred_at',occurred_at,'reason',reason,'actor_id',actor_id)
		`, event, string(fields)).Scan(&result)
		if err != nil {
			return nil, err
		}
		if err := tx.QueryRow(ctx, `SELECT `+orderJSON+` FROM core.purchase_orders o WHERE o.id=$1`, id).Scan(&after); err != nil {
			return nil, err
		}
		return result, audit(ctx, tx, actor, input.Type, "purchase_order", id, input.Reason, version+1, before, after)
	})
}

func reportDelay(ctx context.Context, tx pgx.Tx, order, event string, input OrderEvent, date string) error {
	_, err := tx.Exec(ctx, `
		WITH incident AS (
			INSERT INTO core.delay_incidents(purchase_order_id,event_id,reported_at,reason)
			VALUES($1,$2::text::uuid,$3,$4)
			ON CONFLICT (purchase_order_id) WHERE resolved_at IS NULL DO NOTHING RETURNING id
		)
		INSERT INTO core.workflow_tasks(delay_incident_id,role_id,status,due_on)
		SELECT i.id,r.id,'OPEN',$5::text::date FROM incident i CROSS JOIN core.roles r WHERE r.code='PROCUREMENT'
	`, order, event, input.At, input.Reason, date)
	return err
}

func recordReceipts(ctx context.Context, tx pgx.Tx, actor Actor, order, event, date string, input OrderEvent) ([]json.RawMessage, error) {
	codes := make(map[int]string, len(input.Receipts))
	sequence := make([]string, 0, len(input.Receipts))
	for _, i := range input.Receipts {
		var code string
		if err := tx.QueryRow(ctx, `SELECT material_code FROM core.purchase_order_items WHERE purchase_order_id=$1 AND line_no=$2`, order, i.Line).Scan(&code); err != nil {
			return nil, err
		}
		codes[i.Line] = code
		sequence = append(sequence, code)
	}
	slices.Sort(sequence)
	for _, code := range slices.Compact(sequence) {
		if err := lockMaterial(ctx, tx, code); err != nil {
			return nil, err
		}
	}
	balances := make([]json.RawMessage, 0, len(input.Receipts))
	for _, i := range input.Receipts {
		tag, err := tx.Exec(ctx, `
			UPDATE core.purchase_order_items i
			SET quantity_received=quantity_received+$3::text::numeric,
			    actual_lead_days=CASE WHEN quantity_received+$3::text::numeric=quantity_ordered THEN $4::text::date-o.issued_on END
			FROM core.purchase_orders o WHERE o.id=i.purchase_order_id AND i.purchase_order_id=$1 AND i.line_no=$2
			  AND quantity_received+$3::text::numeric<=quantity_ordered
		`, order, i.Line, string(i.Quantity), date)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, fmt.Errorf("%w: recepción excede lo pendiente", ErrConflict)
		}
		source := "event:" + event + ":" + strconv.Itoa(i.Line)
		if _, err := tx.Exec(ctx, `
			INSERT INTO core.receipts(purchase_order_id,line_no,warehouse_id,received_on,quantity,source_key)
			SELECT $1,$2,id,$3::text::date,$4::text::numeric,$5 FROM core.warehouses WHERE code='MAIN'
		`, order, i.Line, date, string(i.Quantity), source); err != nil {
			return nil, err
		}
		movement, err := recordStock(ctx, tx, actor, source, Movement{
			Code: codes[i.Line], Type: "RECEIPT", Quantity: i.Quantity, Order: &order, At: input.At, Reason: input.Reason,
		}, "")
		if err != nil {
			return nil, err
		}
		balances = append(balances, movement)
	}
	var complete bool
	err := tx.QueryRow(ctx, `
		UPDATE core.purchase_orders o SET status=CASE WHEN pending.open THEN 'PARTIALLY_RECEIVED' ELSE 'RECEIVED' END,
			received_on=CASE WHEN NOT pending.open THEN $2::text::date END
		FROM (SELECT EXISTS(SELECT 1 FROM core.purchase_order_items WHERE purchase_order_id=$1 AND quantity_received<quantity_ordered) AS open) pending
		WHERE id=$1 RETURNING NOT pending.open
	`, order, date).Scan(&complete)
	if err != nil {
		return nil, err
	}
	if complete {
		_, err = tx.Exec(ctx, `
			WITH resolved AS (
			   UPDATE core.delay_incidents SET resolved_at=$2 WHERE purchase_order_id=$1 AND resolved_at IS NULL RETURNING id
			)
			UPDATE core.workflow_tasks SET status='COMPLETED' WHERE delay_incident_id IN (SELECT id FROM resolved)
		`, order, input.At)
	}
	return balances, err
}
