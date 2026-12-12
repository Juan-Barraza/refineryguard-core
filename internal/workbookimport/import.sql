-- Executed inside the import transaction after the validated workbook is staged.
CREATE TEMP TABLE stage_material ON COMMIT DROP AS
SELECT m.* FROM import_payload p, jsonb_to_recordset(p.data->'materials') AS m(
    code varchar(80), description text, class char(1), unit varchar(40), is_new boolean,
    part_number text, brand text, family text, equipment_code text, equipment_type text,
    criticalities jsonb, code_type text, registered_on date, installed_quantity numeric(20,6),
    nominal_lead_days integer, unit_cost_cop numeric(20,6), supplier_id varchar(80),
    supplier_name text, qualified_supplier_id varchar(80)
);
CREATE TEMP TABLE stage_policy ON COMMIT DROP AS
SELECT x.* FROM import_payload p, jsonb_to_recordset(p.data->'parameters') AS x(
    material_code varchar(80), physical_qty numeric(20,6), rca numeric(20,6),
    theoretical_pp numeric(20,6), pp integer, sm integer, horizon_years numeric(8,4),
    suggested_qty numeric(20,6)
);
CREATE TEMP TABLE stage_month ON COMMIT DROP AS
SELECT x.* FROM import_payload p, jsonb_to_recordset(p.data->'history') AS x(
    material_code varchar(80), month date, demand numeric(20,6), consumption numeric(20,6),
    opening_stock numeric(20,6), closing_stock numeric(20,6), receipts numeric(20,6),
    shortage numeric(20,6), in_transit numeric(20,6), pp integer, sm integer
);
CREATE TEMP TABLE stage_plan ON COMMIT DROP AS
SELECT x.* FROM import_payload p, jsonb_to_recordset(p.data->'plans') AS x(
    id varchar(80), material_code varchar(80), plan_type text, planned_on date, needed_on date,
    quantity numeric(20,6), status varchar(16), executed_on date, cancelled_on date
);
CREATE TEMP TABLE stage_order ON COMMIT DROP AS
SELECT x.* FROM import_payload p, jsonb_to_recordset(p.data->'orders') AS x(
    id varchar(80), workbook_line_key text, material_code varchar(80),
    supplier_id varchar(80), supplier_name text, origin text, plan_id varchar(80),
    issued_on date, promised_on date, received_on date, quantity_ordered numeric(20,6),
    quantity_received numeric(20,6), unit_price_cop numeric(20,6), actual_lead_days integer,
    status varchar(24)
);

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM core.purchase_order_items i
        WHERE i.workbook_line_key IS NULL
          AND EXISTS (SELECT 1 FROM stage_order s WHERE s.id = i.purchase_order_id)
    ) THEN
        RAISE EXCEPTION 'Existing order has untracked lines; refusing to duplicate it';
    END IF;
END
$$;

WITH names AS (
    SELECT supplier_id AS id, supplier_name AS name FROM stage_material
    UNION ALL SELECT qualified_supplier_id, NULL FROM stage_material
    UNION ALL SELECT supplier_id, supplier_name FROM stage_order
), suppliers AS (
    SELECT id, MAX(name) AS name FROM names WHERE id IS NOT NULL GROUP BY id
)
INSERT INTO core.suppliers AS dst (id, name)
SELECT id, COALESCE(name,id) FROM suppliers
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, updated_at = now()
WHERE EXISTS (SELECT 1 FROM suppliers s WHERE s.id = dst.id AND s.name IS NOT NULL)
  AND dst.name IS DISTINCT FROM EXCLUDED.name;

INSERT INTO core.materials AS dst (
    code, description, class, unit, is_new, part_number, brand, family, equipment_code,
    equipment_type, criticalities, code_type, registered_on, installed_quantity,
    nominal_lead_days, unit_cost_cop, supplier_id
)
SELECT code, description, class, unit, is_new, part_number, brand, family, equipment_code,
       equipment_type, criticalities, code_type, registered_on, installed_quantity,
       nominal_lead_days, unit_cost_cop, supplier_id
FROM stage_material
ON CONFLICT (code) DO UPDATE SET description = EXCLUDED.description, class = EXCLUDED.class,
    unit = EXCLUDED.unit, is_new = EXCLUDED.is_new, part_number = EXCLUDED.part_number,
    brand = EXCLUDED.brand, family = EXCLUDED.family, equipment_code = EXCLUDED.equipment_code,
    equipment_type = EXCLUDED.equipment_type, criticalities = EXCLUDED.criticalities,
    code_type = EXCLUDED.code_type, registered_on = EXCLUDED.registered_on,
    installed_quantity = EXCLUDED.installed_quantity, nominal_lead_days = EXCLUDED.nominal_lead_days,
    unit_cost_cop = EXCLUDED.unit_cost_cop, supplier_id = EXCLUDED.supplier_id, updated_at = now();

UPDATE core.material_suppliers link SET is_primary = false
FROM stage_material m
WHERE link.material_code = m.code AND link.is_primary AND link.supplier_id IS DISTINCT FROM m.supplier_id;

INSERT INTO core.material_suppliers AS dst (material_code, supplier_id, is_primary, is_qualified)
SELECT code, supplier_id, BOOL_OR(primary_link), CASE WHEN BOOL_OR(qualified_link) THEN true END
FROM (
    SELECT code, supplier_id, true AS primary_link, false AS qualified_link FROM stage_material
    UNION ALL
    SELECT code, qualified_supplier_id, false, true FROM stage_material
) links
WHERE supplier_id IS NOT NULL
GROUP BY code, supplier_id
ON CONFLICT (material_code, supplier_id) DO UPDATE SET
    is_primary = EXCLUDED.is_primary, is_qualified = COALESCE(EXCLUDED.is_qualified, dst.is_qualified);

INSERT INTO core.inventory_cutoffs (material_code, warehouse_id, as_of, physical_qty)
SELECT s.material_code,w.id,p.as_of,s.physical_qty
FROM stage_policy s CROSS JOIN core.warehouses w CROSS JOIN import_payload p WHERE w.code = 'MAIN'
ON CONFLICT (material_code, warehouse_id, as_of) DO UPDATE SET physical_qty = EXCLUDED.physical_qty;

-- This seed must never overwrite a warehouse balance changed by live operations.
INSERT INTO core.inventory_balances (material_code, warehouse_id, as_of, physical_qty)
SELECT s.material_code,w.id,p.as_of,s.physical_qty
FROM stage_policy s CROSS JOIN core.warehouses w CROSS JOIN import_payload p WHERE w.code = 'MAIN'
ON CONFLICT (material_code, warehouse_id) DO NOTHING;

UPDATE core.stock_policies old
SET is_current = false, valid_to = LEAST(old.valid_to, p.policy_start - 1)
FROM stage_policy s CROSS JOIN import_payload p
WHERE old.material_code = s.material_code AND old.valid_from < p.policy_start AND old.is_current;

INSERT INTO core.stock_policies (material_code, material_class, version, pp, sm,
    valid_from, valid_to, is_current, rca, theoretical_pp, horizon_years, suggested_qty)
SELECT s.material_code,m.class,COALESCE(policy.max_version,0)+1,s.pp,s.sm,p.policy_start,
       policy.next_policy - 1, policy.next_policy IS NULL, s.rca,s.theoretical_pp,s.horizon_years,s.suggested_qty
FROM stage_policy s
JOIN stage_material m ON m.code = s.material_code
CROSS JOIN import_payload p
CROSS JOIN LATERAL (
    SELECT MAX(old.version) AS max_version,
        MIN(old.valid_from) FILTER (WHERE old.valid_from > p.policy_start) AS next_policy
    FROM core.stock_policies old WHERE old.material_code = s.material_code
) policy
ON CONFLICT (material_code, valid_from) DO UPDATE SET pp = EXCLUDED.pp, sm = EXCLUDED.sm,
    valid_to = EXCLUDED.valid_to, is_current = EXCLUDED.is_current, rca = EXCLUDED.rca,
    theoretical_pp = EXCLUDED.theoretical_pp, horizon_years = EXCLUDED.horizon_years,
    suggested_qty = EXCLUDED.suggested_qty;

INSERT INTO core.monthly_history (
    material_code, month, demand, consumption, opening_stock, closing_stock, receipts, shortage, in_transit, pp, sm
)
SELECT material_code, month, demand, consumption, opening_stock, closing_stock, receipts, shortage, in_transit, pp, sm
FROM stage_month
ON CONFLICT (material_code, month) DO UPDATE SET demand = EXCLUDED.demand, consumption = EXCLUDED.consumption,
    opening_stock = EXCLUDED.opening_stock, closing_stock = EXCLUDED.closing_stock, receipts = EXCLUDED.receipts,
    shortage = EXCLUDED.shortage, in_transit = EXCLUDED.in_transit, pp = EXCLUDED.pp, sm = EXCLUDED.sm, imported_at = now();

INSERT INTO core.plans AS dst (id, plan_type, planned_on, needed_on, status, executed_on, cancelled_on)
SELECT DISTINCT id, plan_type, planned_on, needed_on, status, executed_on, cancelled_on FROM stage_plan
ON CONFLICT (id) DO UPDATE SET plan_type = EXCLUDED.plan_type, planned_on = EXCLUDED.planned_on,
    needed_on = EXCLUDED.needed_on, status = EXCLUDED.status, executed_on = EXCLUDED.executed_on,
    cancelled_on = EXCLUDED.cancelled_on, updated_at = now()
WHERE dst.version = 1;

INSERT INTO core.plan_items (plan_id, material_code, quantity)
SELECT s.id,s.material_code,s.quantity FROM stage_plan s JOIN core.plans p ON p.id=s.id WHERE p.version=1
ON CONFLICT (plan_id, material_code) DO UPDATE SET quantity = EXCLUDED.quantity;

INSERT INTO core.purchase_orders AS dst (id, supplier_id, origin, issued_on, promised_on, received_on, status)
SELECT id, supplier_id, origin, issued_on, promised_on, MAX(received_on), status FROM stage_order
GROUP BY id, supplier_id, origin, issued_on, promised_on, status
ON CONFLICT (id) DO UPDATE SET supplier_id = EXCLUDED.supplier_id, origin = EXCLUDED.origin,
    issued_on = EXCLUDED.issued_on, promised_on = EXCLUDED.promised_on, received_on = EXCLUDED.received_on,
    status = EXCLUDED.status, updated_at = now()
WHERE dst.version = 1;

WITH new_line_numbers AS (
    SELECT s.*, COALESCE(prior.max_line,0)
        + row_number() OVER (PARTITION BY s.id ORDER BY s.workbook_line_key) AS candidate_line
    FROM stage_order s
    JOIN core.purchase_orders o ON o.id=s.id AND o.version=1
    CROSS JOIN LATERAL (
        SELECT MAX(i.line_no) AS max_line FROM core.purchase_order_items i WHERE i.purchase_order_id=s.id
    ) prior
)
INSERT INTO core.purchase_order_items (purchase_order_id, line_no, workbook_line_key, material_code,
    plan_id, quantity_ordered, quantity_received, unit_price_cop, nominal_lead_days, actual_lead_days)
SELECT s.id,COALESCE(i.line_no,s.candidate_line)::integer,s.workbook_line_key,s.material_code,
       s.plan_id,s.quantity_ordered,s.quantity_received,s.unit_price_cop,m.nominal_lead_days,s.actual_lead_days
FROM new_line_numbers s
JOIN stage_material m ON m.code = s.material_code
LEFT JOIN core.purchase_order_items i ON i.purchase_order_id=s.id AND i.workbook_line_key=s.workbook_line_key
ON CONFLICT (purchase_order_id, workbook_line_key) DO UPDATE SET material_code = EXCLUDED.material_code,
    plan_id = EXCLUDED.plan_id, quantity_ordered = EXCLUDED.quantity_ordered, quantity_received = EXCLUDED.quantity_received,
    unit_price_cop = EXCLUDED.unit_price_cop, nominal_lead_days = EXCLUDED.nominal_lead_days,
    actual_lead_days = EXCLUDED.actual_lead_days;

DELETE FROM core.receipts r
USING stage_order s, core.purchase_order_items i, core.purchase_orders o
WHERE i.purchase_order_id=s.id AND i.workbook_line_key=s.workbook_line_key AND o.id=s.id AND o.version=1
  AND r.purchase_order_id=i.purchase_order_id AND r.line_no=i.line_no
  AND r.source_key='WORKBOOK' AND s.quantity_received=0;

INSERT INTO core.receipts (purchase_order_id, line_no, warehouse_id, received_on, quantity, source_key)
SELECT i.purchase_order_id,i.line_no,w.id,s.received_on,s.quantity_received,'WORKBOOK'
FROM stage_order s JOIN core.purchase_order_items i ON i.purchase_order_id=s.id AND i.workbook_line_key=s.workbook_line_key
JOIN core.purchase_orders o ON o.id=s.id AND o.version=1
CROSS JOIN core.warehouses w
WHERE w.code='MAIN' AND s.quantity_received>0
ON CONFLICT (purchase_order_id, line_no, source_key) DO UPDATE SET
    received_on = EXCLUDED.received_on, quantity = EXCLUDED.quantity;

-- Counts are scoped to workbook keys. Operational orders and plans must not be silently overwritten.
DO $$
BEGIN
    IF (SELECT COUNT(*) FROM stage_material s JOIN core.materials m ON m.code=s.code)
        <> (SELECT COUNT(*) FROM stage_material)
      OR (SELECT COUNT(*) FROM stage_policy s CROSS JOIN import_payload p
            JOIN core.inventory_cutoffs c ON c.as_of=p.as_of
            JOIN core.warehouses w ON w.id=c.warehouse_id AND w.code='MAIN'
            JOIN core.stock_policies t ON t.material_code=c.material_code AND t.valid_from=p.policy_start
            WHERE c.material_code=s.material_code AND c.physical_qty=s.physical_qty
              AND (t.pp,t.sm,t.rca,t.theoretical_pp,t.suggested_qty)
                  IS NOT DISTINCT FROM (s.pp,s.sm,s.rca,s.theoretical_pp,s.suggested_qty))
        <> (SELECT COUNT(*) FROM stage_policy)
      OR (SELECT COUNT(*) FROM stage_month s JOIN core.monthly_history h
            ON h.material_code=s.material_code AND h.month=s.month)
        <> (SELECT COUNT(*) FROM stage_month)
      OR (SELECT COUNT(*) FROM stage_plan s JOIN core.plan_items i ON i.plan_id=s.id AND i.material_code=s.material_code
            JOIN core.plans p ON p.id=s.id AND p.version=1)
        <> (SELECT COUNT(*) FROM stage_plan)
      OR (SELECT COUNT(*) FROM stage_order s JOIN core.purchase_order_items i
            ON i.purchase_order_id=s.id AND i.workbook_line_key=s.workbook_line_key
            JOIN core.purchase_orders o ON o.id=s.id AND o.version=1)
        <> (SELECT COUNT(*) FROM stage_order)
      OR (SELECT COUNT(*) FROM stage_order s JOIN core.purchase_order_items i
            ON i.purchase_order_id=s.id AND i.workbook_line_key=s.workbook_line_key
            JOIN core.receipts r ON r.purchase_order_id=i.purchase_order_id AND r.line_no=i.line_no AND r.source_key='WORKBOOK'
            WHERE r.quantity=s.quantity_received AND r.received_on=s.received_on)
        <> (SELECT COUNT(*) FROM stage_order WHERE quantity_received>0)
    THEN
        RAISE EXCEPTION 'Workbook reconciliation failed; check imported keys and existing operational versions';
    END IF;
END
$$;
