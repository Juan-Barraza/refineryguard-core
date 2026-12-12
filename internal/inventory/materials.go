package inventory

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Materials struct{ DB *pgxpool.Pool }

// Both endpoints use the same projection. Purchases still in transit never modify physical stock.
const materialSummary = `
	SELECT m.code, m.supplier_id, jsonb_build_object(
		'code',m.code,'description',m.description,'class',m.class,'unit',m.unit,
		'is_new',m.is_new,'supplier_id',m.supplier_id,'nominal_lead_days',m.nominal_lead_days,
        'qualified_suppliers',COALESCE((SELECT jsonb_agg(s.supplier_id ORDER BY s.supplier_id) FROM core.material_suppliers s WHERE s.material_code=m.code AND s.is_qualified),'[]'::jsonb),'installed_quantity',m.installed_quantity,'unit_cost_cop',m.unit_cost_cop,
		'stock_on_hand',a.stock_on_hand,'in_transit',a.in_transit,
        'reserved_qty',res.qty,'available_qty',a.stock_on_hand-res.qty,
		'inventory_position',a.stock_on_hand+a.in_transit,'updated_at',a.updated_at,
		'policy',CASE WHEN p.version IS NULL THEN NULL
		              ELSE jsonb_build_object('pp',p.pp,'sm',p.sm,'version',p.version) END
	) AS item
	FROM core.materials m
	JOIN core.material_availability a ON a.code=m.code
	CROSS JOIN LATERAL (SELECT COALESCE(sum(quantity),0) AS qty FROM core.inventory_reservations
        WHERE material_code=m.code AND status='ACTIVE') res
    LEFT JOIN core.stock_policies p ON p.material_code=m.code AND p.is_current
`

func (m Materials) List(ctx context.Context, class, search string, page, size int64) (json.RawMessage, error) {
	var result json.RawMessage
	err := m.DB.QueryRow(ctx, `
		WITH matched AS (
			SELECT code FROM core.materials
			WHERE ($1='' OR class::text=$1)
			AND ($2='' OR strpos(lower(code),lower($2))>0 OR strpos(lower(description),lower($2))>0)
		), page_rows AS (
			SELECT code FROM matched ORDER BY code LIMIT $4::bigint OFFSET ($3::bigint-1)*$4::bigint
		), data AS (`+materialSummary+` JOIN page_rows pr ON pr.code=m.code)
		SELECT jsonb_build_object(
			'page',$3::bigint,'page_size',$4::bigint,'total',(SELECT count(*) FROM matched),
			'items',coalesce(jsonb_agg(data.item ORDER BY data.code),'[]'::jsonb)
		)
		FROM data`, class, search, page, size).Scan(&result)
	return result, err
}

func (m Materials) Detail(ctx context.Context, code, owner string) (json.RawMessage, error) {
	var result json.RawMessage
	err := m.DB.QueryRow(ctx, `
		WITH material AS (`+materialSummary+` WHERE m.code=$1)
		SELECT material.item || jsonb_build_object(
			'supplier',(SELECT jsonb_build_object('id',s.id,'name',s.name,'status',s.status)
			            FROM core.suppliers s WHERE s.id=material.supplier_id),
			'history',coalesce((
				SELECT jsonb_agg(jsonb_build_object(
					'month',to_char(h.month,'YYYY-MM'),'demand',h.demand,'consumption',h.consumption,
					'opening_stock',h.opening_stock,'closing_stock',h.closing_stock,
					'receipts',h.receipts,'shortage',h.shortage
				) ORDER BY h.month)
				FROM core.monthly_history h WHERE h.material_code=material.code
			),'[]'::jsonb),
			'open_orders',coalesce((
				SELECT jsonb_agg(jsonb_build_object(
					'id',o.id,'version',o.version,'supplier_id',o.supplier_id,'status',o.status,
					'issued_on',o.issued_on,'promised_on',o.promised_on,
					'revised_eta',o.revised_eta,'received_on',o.received_on,'items',lines.items
				) ORDER BY coalesce(o.revised_eta,o.promised_on) NULLS LAST,o.id)
				FROM core.purchase_orders o
				JOIN LATERAL (
					SELECT jsonb_agg(jsonb_build_object(
						'line_no',i.line_no,'material_code',i.material_code,
						'quantity_ordered',i.quantity_ordered,'quantity_received',i.quantity_received,
						'unit_price_cop',i.unit_price_cop,'plan_id',i.plan_id,'nominal_lead_days',i.nominal_lead_days
					) ORDER BY i.line_no) AS items
					FROM core.open_purchase_quantities q
					JOIN core.purchase_order_items i ON i.purchase_order_id=q.purchase_order_id AND i.line_no=q.line_no
					WHERE q.purchase_order_id=o.id AND q.material_code=material.code
				) lines ON lines.items IS NOT NULL
			),'[]'::jsonb),
			'plans',coalesce((
				SELECT jsonb_agg(jsonb_build_object(
					'plan_id',p.id,'planned_on',p.planned_on,'needed_on',p.needed_on,
					'quantity',i.quantity,'status',p.status
				) ORDER BY p.needed_on,p.id)
				FROM core.plan_items i JOIN core.plans p ON p.id=i.plan_id
				WHERE i.material_code=material.code
			),'[]'::jsonb),
			'forecast',latest.indicators->'forecast',
            'analysis',CASE WHEN latest.id IS NOT NULL THEN latest.indicators ||
                jsonb_build_object('job_id',latest.id,'as_of',latest.as_of) END
		)
		FROM material
        LEFT JOIN LATERAL (
            SELECT j.id,j.as_of,core.analysis_indicators(x.item) AS indicators
            FROM core.analysis_jobs j
            CROSS JOIN LATERAL jsonb_array_elements(j.result_payload->'results') x(item)
            WHERE j.created_by=$2 AND j.status='SUCCEEDED' AND x.item->>'code'=material.code
            ORDER BY j.as_of DESC,j.created_at DESC,j.id DESC LIMIT 1
        ) latest ON true`, code, owner).Scan(&result)
	return result, err
}
