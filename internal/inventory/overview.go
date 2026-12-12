package inventory

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Overview struct{ DB *pgxpool.Pool }

// Read endpoints and transitions must report the same technical gate.
const RequiresTechnical = `(r.requires_technical OR
    (r.action='REVIEW_POLICY' AND EXISTS (SELECT 1 FROM core.materials m WHERE m.code=r.material_code AND m.class IN ('A','B'))) OR
    (r.action='BUY' AND r.quantity>0 AND NOT EXISTS (
      SELECT 1 FROM core.material_suppliers s WHERE s.material_code=r.material_code AND s.is_qualified IS TRUE)))`

const RecommendationJSON = `jsonb_build_object(
	'id',r.id,'material_code',r.material_code,'action',r.action,'quantity',r.quantity,
	'due_on',r.due_on,'priority',r.priority,'reason_codes',r.reason_codes,'evidence_ids',r.evidence_ids,
	'proposed_policy',CASE WHEN r.proposed_pp IS NOT NULL THEN jsonb_build_object('pp',r.proposed_pp,'sm',r.proposed_sm) END,
    'requires_technical',` + RequiresTechnical + `,'status',r.status,'version',r.version,
	'created_at',r.created_at,'simulation',NULL,'budget_unit_cost_cop',r.budget_unit_cost_cop)`

func (o Overview) Dashboard(ctx context.Context) (json.RawMessage, error) {
	var result json.RawMessage
	err := o.DB.QueryRow(ctx, `
		WITH cutoff AS (
			SELECT COALESCE(max(as_of), (now() AT TIME ZONE 'America/Bogota')::date) AS day,
			       COALESCE(max(updated_at),now()) AS updated_at FROM core.inventory_balances
		), history AS (
			SELECT h.*, m.class FROM core.monthly_history h
			JOIN core.materials m ON m.code=h.material_code CROSS JOIN cutoff c
			WHERE h.month + interval '1 month - 1 day' <= c.day
			  AND h.month + interval '1 month - 1 day' > c.day - interval '12 months'
		), by_class AS (
			SELECT m.class, count(DISTINCT m.code) AS materials_count,
			       sum(LEAST(h.consumption,h.demand)) FILTER (WHERE h.consumption IS NOT NULL AND h.demand IS NOT NULL)
			       / NULLIF(sum(h.demand) FILTER (WHERE h.consumption IS NOT NULL),0) AS service
			FROM core.materials m LEFT JOIN history h ON h.material_code=m.code GROUP BY m.class
		), needs AS (
			SELECT p.id,p.needed_on,i.material_code,a.stock_on_hand,
			       sum(i.quantity) OVER (PARTITION BY i.material_code ORDER BY p.needed_on,p.id) AS required
			FROM core.plans p JOIN core.plan_items i ON i.plan_id=p.id
			JOIN core.material_availability a ON a.code=i.material_code WHERE p.status='ACTIVE'
		)
		SELECT jsonb_build_object(
			'as_of',c.day,'updated_at',c.updated_at,'currency','COP',
			'capital_cop',COALESCE((SELECT round(sum(a.stock_on_hand*m.unit_cost_cop))
				FROM core.material_availability a JOIN core.materials m ON m.code=a.code),0),
			'service_by_class',COALESCE((SELECT jsonb_agg(to_jsonb(by_class) ORDER BY class) FROM by_class),'[]'::jsonb),
			'critical_shortages_material_months',(SELECT count(*) FROM history WHERE class IN ('A','B') AND shortage>0),
			'overdue_purchase_orders',(SELECT count(DISTINCT purchase_order_id) FROM core.open_purchase_quantities WHERE expected_on<c.day),
			'open_purchase_orders',(SELECT count(DISTINCT purchase_order_id) FROM core.open_purchase_quantities),
			'plans_at_risk',(SELECT count(DISTINCT id) FROM needs n WHERE n.required > n.stock_on_hand + COALESCE((
				SELECT sum(q.quantity) FROM core.open_purchase_quantities q
				WHERE q.material_code=n.material_code AND q.expected_on<=n.needed_on),0))
		) FROM cutoff c`).Scan(&result)
	return result, err
}

func (o Overview) Suppliers(ctx context.Context, page, size int64, search string) (json.RawMessage, error) {
	return o.page(ctx, page, size, `
		SELECT s.id AS ordering, jsonb_build_object('id',s.id,'name',s.name,'status',s.status,
			'lead_time_p50_days',l.p50,'lead_time_p90_days',l.p90,'observations_count',l.observations) AS item
		FROM core.suppliers s LEFT JOIN LATERAL (
			SELECT round(percentile_cont(0.5) WITHIN GROUP (ORDER BY i.actual_lead_days))::int AS p50,
			       round(percentile_cont(0.9) WITHIN GROUP (ORDER BY i.actual_lead_days))::int AS p90,
			       count(*) AS observations
			FROM core.purchase_order_items i JOIN core.purchase_orders po ON po.id=i.purchase_order_id
			WHERE po.supplier_id=s.id AND po.status='RECEIVED' AND i.actual_lead_days>0
		) l ON true
		WHERE $3='' OR strpos(lower(s.name),lower($3))>0 OR strpos(lower(s.id),lower($3))>0
	`, search)
}

func (o Overview) Plans(ctx context.Context, page, size int64, statuses []string) (json.RawMessage, error) {
	return o.page(ctx, page, size, `
		SELECT p.needed_on::text || ':' || p.id AS ordering,
		       jsonb_build_object('id',p.id,'planned_on',p.planned_on,'needed_on',p.needed_on,'status',p.status,
		           'version',p.version,'executed_on',p.executed_on,'cancelled_on',p.cancelled_on,
		           'items',COALESCE((SELECT jsonb_agg(jsonb_build_object('material_code',i.material_code,'quantity',i.quantity)
		                       ORDER BY i.material_code) FROM core.plan_items i WHERE i.plan_id=p.id),'[]'::jsonb)) AS item
		FROM core.plans p WHERE cardinality($3::text[])=0 OR p.status=ANY($3)
	`, statuses)
}

func (o Overview) Orders(ctx context.Context, page, size int64, statuses []string) (json.RawMessage, error) {
	return o.page(ctx, page, size, `
		SELECT o.id AS ordering,
		       jsonb_build_object('id',o.id,'supplier_id',o.supplier_id,'status',o.status,'issued_on',o.issued_on,
		           'promised_on',o.promised_on,'received_on',o.received_on,'revised_eta',o.revised_eta,'items',
		           COALESCE((SELECT jsonb_agg(jsonb_build_object(
		               'line_no',i.line_no,'material_code',i.material_code,'quantity_ordered',i.quantity_ordered,
		               'quantity_received',i.quantity_received,'unit_price_cop',i.unit_price_cop,
		               'plan_id',i.plan_id,'nominal_lead_days',i.nominal_lead_days)
		               ORDER BY i.line_no) FROM core.purchase_order_items i WHERE i.purchase_order_id=o.id),'[]'::jsonb)) AS item
		FROM core.purchase_orders o WHERE cardinality($3::text[])=0 OR o.status=ANY($3)
	`, statuses)
}

func (o Overview) Recommendations(ctx context.Context, page, size int64, statuses []string, priority, class string) (json.RawMessage, error) {
	return o.page(ctx, page, size, `
		SELECT (CASE r.priority WHEN 'CRITICAL' THEN 1 WHEN 'HIGH' THEN 2 WHEN 'NORMAL' THEN 3 ELSE 4 END)::text
		       || ':' || COALESCE(r.due_on::text,'9999-12-31') || ':' || r.id::text AS ordering,
		       `+RecommendationJSON+` AS item
		FROM core.recommendations r JOIN core.materials m ON m.code=r.material_code
		WHERE (cardinality($3::text[])=0 OR r.status=ANY($3))
		  AND ($4='' OR r.priority=$4) AND ($5='' OR m.class::text=$5)
	`, statuses, priority, class)
}

func (o Overview) Recommendation(ctx context.Context, id string) (json.RawMessage, error) {
	var result json.RawMessage
	err := o.DB.QueryRow(ctx, `SELECT `+RecommendationJSON+` FROM core.recommendations r WHERE id=$1::text::uuid`, id).Scan(&result)
	return result, err
}

func (o Overview) page(ctx context.Context, page, size int64, query string, filters ...any) (json.RawMessage, error) {
	var result json.RawMessage
	err := o.DB.QueryRow(ctx, `
		WITH matched AS (`+query+`), selected AS (
			SELECT * FROM matched ORDER BY ordering LIMIT $2::bigint OFFSET ($1::bigint-1)*$2::bigint
		)
		SELECT jsonb_build_object('page',$1::bigint,'page_size',$2::bigint,'total',(SELECT count(*) FROM matched),
		       'items',COALESCE(jsonb_agg(item ORDER BY ordering),'[]'::jsonb)) FROM selected
	`, append([]any{page, size}, filters...)...).Scan(&result)
	return result, err
}
