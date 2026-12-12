BEGIN;

ALTER TABLE core.suppliers ADD COLUMN uid uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;

ALTER TABLE core.materials
    ADD COLUMN uid uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD COLUMN part_number text,
    ADD COLUMN brand text,
    ADD COLUMN family text,
    ADD COLUMN equipment_code text,
    ADD COLUMN equipment_type text,
    ADD COLUMN criticalities jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(criticalities) = 'object'),
    ADD COLUMN code_type text,
    ADD COLUMN registered_on date,
    ALTER COLUMN unit_cost_cop TYPE numeric(20,6);

CREATE TABLE core.material_suppliers (
    material_code varchar(80) REFERENCES core.materials(code),
    supplier_id varchar(80) REFERENCES core.suppliers(id),
    is_primary boolean NOT NULL DEFAULT false,
    is_qualified boolean,
    PRIMARY KEY (material_code, supplier_id)
);
CREATE UNIQUE INDEX material_suppliers_one_primary
    ON core.material_suppliers (material_code) WHERE is_primary;
CREATE INDEX material_suppliers_supplier_idx ON core.material_suppliers (supplier_id);
INSERT INTO core.material_suppliers (material_code, supplier_id, is_primary)
SELECT code, supplier_id, true FROM core.materials WHERE supplier_id IS NOT NULL;

CREATE TABLE core.warehouses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code varchar(80) NOT NULL UNIQUE,
    name text NOT NULL
);
INSERT INTO core.warehouses (code, name) VALUES ('MAIN', 'Bodega principal');

ALTER TABLE core.inventory_balances ADD COLUMN warehouse_id uuid REFERENCES core.warehouses(id);
UPDATE core.inventory_balances SET warehouse_id = (SELECT id FROM core.warehouses WHERE code = 'MAIN');
ALTER TABLE core.inventory_balances
    ALTER COLUMN warehouse_id SET NOT NULL,
    DROP CONSTRAINT inventory_balances_pkey,
    ADD PRIMARY KEY (material_code, warehouse_id);

CREATE TABLE core.inventory_cutoffs (
    material_code varchar(80) REFERENCES core.materials(code),
    warehouse_id uuid REFERENCES core.warehouses(id),
    as_of date NOT NULL,
    physical_qty numeric(20,6) NOT NULL CHECK (physical_qty >= 0),
    PRIMARY KEY (material_code, warehouse_id, as_of)
);

ALTER TABLE core.inventory_movements ADD COLUMN warehouse_id uuid REFERENCES core.warehouses(id);
UPDATE core.inventory_movements SET warehouse_id = (SELECT id FROM core.warehouses WHERE code = 'MAIN');
ALTER TABLE core.inventory_movements ALTER COLUMN warehouse_id SET NOT NULL;

ALTER TABLE core.stock_policies
    ADD COLUMN rca numeric(20,6) CHECK (rca >= 0),
    ADD COLUMN theoretical_pp integer CHECK (theoretical_pp >= 1),
    ADD COLUMN horizon_years numeric(8,4) CHECK (horizon_years > 0),
    ADD COLUMN suggested_qty numeric(20,6) CHECK (suggested_qty >= 0),
    ADD UNIQUE (material_code, valid_from),
    ADD CHECK (material_class NOT IN ('D', 'E') OR
        (rca IS NULL AND theoretical_pp IS NULL AND horizon_years IS NULL AND suggested_qty IS NULL));

ALTER TABLE core.plans
    ADD COLUMN uid uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD COLUMN plan_type text,
    ADD CHECK (executed_on IS NULL OR executed_on >= planned_on),
    ADD CHECK (cancelled_on IS NULL OR cancelled_on >= planned_on);
CREATE INDEX plans_status_needed_idx ON core.plans (status, needed_on);
CREATE INDEX plan_items_material_idx ON core.plan_items (material_code);

ALTER TABLE core.purchase_orders
    ADD COLUMN uid uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD COLUMN origin text,
    ADD CHECK (promised_on IS NULL OR promised_on >= issued_on),
    ADD CHECK (received_on IS NULL OR received_on >= issued_on);
CREATE INDEX orders_status_promised_idx ON core.purchase_orders (status, promised_on);
CREATE INDEX orders_supplier_issued_idx ON core.purchase_orders (supplier_id, issued_on);
ALTER TABLE core.purchase_order_items
    ALTER COLUMN unit_price_cop TYPE numeric(20,6),
    ADD COLUMN actual_lead_days integer CHECK (actual_lead_days >= 0),
    ADD COLUMN workbook_line_key text,
    ADD UNIQUE (purchase_order_id, workbook_line_key),
    ADD FOREIGN KEY (plan_id) REFERENCES core.plans(id);

CREATE TABLE core.receipts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purchase_order_id varchar(80) NOT NULL,
    line_no integer NOT NULL,
    warehouse_id uuid NOT NULL REFERENCES core.warehouses(id),
    received_on date NOT NULL,
    quantity numeric(20,6) NOT NULL CHECK (quantity > 0),
    source_key text,
    FOREIGN KEY (purchase_order_id, line_no) REFERENCES core.purchase_order_items(purchase_order_id, line_no),
    UNIQUE (purchase_order_id, line_no, source_key)
);
CREATE INDEX receipts_received_idx ON core.receipts (received_on);
CREATE INDEX history_month_idx ON core.monthly_history (month);

CREATE VIEW core.open_purchase_quantities AS
SELECT i.material_code, i.purchase_order_id, i.line_no,
       COALESCE(o.revised_eta, o.promised_on) AS expected_on,
       i.quantity_ordered - i.quantity_received AS quantity
FROM core.purchase_order_items i
JOIN core.purchase_orders o ON o.id = i.purchase_order_id
WHERE o.status IN ('OPEN', 'PARTIALLY_RECEIVED')
  AND i.quantity_ordered > i.quantity_received;

CREATE TABLE core.import_batches (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source_sha256 text NOT NULL UNIQUE CHECK (source_sha256 ~ '^[a-f0-9]{64}$'),
    importer_version text NOT NULL,
    source_name text NOT NULL,
    as_of date NOT NULL,
    policy_valid_from date NOT NULL CHECK (policy_valid_from >= as_of),
    row_counts jsonb NOT NULL CHECK (jsonb_typeof(row_counts) = 'object'),
    imported_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE core.users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    username text UNIQUE,
    oidc_sub text UNIQUE,
    email_lookup bytea UNIQUE CHECK (octet_length(email_lookup) = 32),
    password_hash text,
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (username IS NOT NULL OR oidc_sub IS NOT NULL OR email_lookup IS NOT NULL)
);
CREATE TABLE core.roles (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code varchar(80) NOT NULL UNIQUE
);
CREATE TABLE core.permissions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code varchar(80) NOT NULL UNIQUE
);
CREATE TABLE core.user_roles (
    user_id uuid REFERENCES core.users(id),
    role_id uuid REFERENCES core.roles(id),
    PRIMARY KEY (user_id, role_id)
);
CREATE TABLE core.role_permissions (
    role_id uuid REFERENCES core.roles(id),
    permission_id uuid REFERENCES core.permissions(id),
    PRIMARY KEY (role_id, permission_id)
);

CREATE TABLE core.inventory_reservations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    material_code varchar(80) NOT NULL,
    plan_id varchar(80) NOT NULL,
    warehouse_id uuid NOT NULL REFERENCES core.warehouses(id),
    quantity numeric(20,6) NOT NULL CHECK (quantity > 0),
    status text NOT NULL CHECK (status IN ('ACTIVE', 'RELEASED', 'CONSUMED')),
    reserved_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (plan_id, material_code) REFERENCES core.plan_items(plan_id, material_code)
);
CREATE INDEX reservations_material_status_idx ON core.inventory_reservations (material_code, status, reserved_at);

CREATE TABLE core.delay_incidents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purchase_order_id varchar(80) NOT NULL REFERENCES core.purchase_orders(id),
    event_id uuid UNIQUE REFERENCES core.purchase_order_events(id),
    reported_at timestamptz NOT NULL,
    resolved_at timestamptz CHECK (resolved_at >= reported_at),
    reason text NOT NULL
);
CREATE INDEX delay_incidents_order_date_idx ON core.delay_incidents (purchase_order_id, reported_at);

CREATE TABLE core.recommendation_approvals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    recommendation_id uuid NOT NULL REFERENCES core.recommendations(id),
    actor_id uuid NOT NULL REFERENCES core.users(id),
    role_id uuid NOT NULL REFERENCES core.roles(id),
    decision text NOT NULL CHECK (decision IN ('APPROVED', 'REJECTED')),
    reason text,
    recommendation_version integer NOT NULL CHECK (recommendation_version > 0),
    decided_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (recommendation_id, recommendation_version, role_id)
);
CREATE TABLE core.workflow_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    recommendation_id uuid NOT NULL REFERENCES core.recommendations(id),
    role_id uuid NOT NULL REFERENCES core.roles(id),
    assigned_user_id uuid REFERENCES core.users(id),
    status text NOT NULL CHECK (status IN ('OPEN', 'COMPLETED', 'CANCELLED')),
    due_on date,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX workflow_status_due_idx ON core.workflow_tasks (status, due_on);

CREATE TABLE core.forecast_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id uuid NOT NULL REFERENCES core.analysis_jobs(id),
    material_code varchar(80) NOT NULL REFERENCES core.materials(code),
    method text NOT NULL,
    as_of date NOT NULL,
    monthly_mean numeric(20,6) CHECK (monthly_mean >= 0),
    mae numeric(20,6) CHECK (mae >= 0),
    UNIQUE (job_id, material_code)
);
CREATE TABLE core.simulation_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id uuid NOT NULL REFERENCES core.analysis_jobs(id),
    material_code varchar(80) NOT NULL REFERENCES core.materials(code),
    seed numeric(20,0) NOT NULL CHECK (seed >= 0),
    iterations integer NOT NULL CHECK (iterations > 0),
    UNIQUE (job_id, material_code)
);
CREATE TABLE core.simulation_results (
    simulation_run_id uuid REFERENCES core.simulation_runs(id),
    scenario text NOT NULL,
    service numeric(12,10) CHECK (service BETWEEN 0 AND 1),
    shortage_months numeric(20,6) CHECK (shortage_months >= 0),
    avg_stock_value_cop numeric(20,6) CHECK (avg_stock_value_cop >= 0),
    total_cost_cop numeric(20,6) CHECK (total_cost_cop >= 0),
    PRIMARY KEY (simulation_run_id, scenario)
);
CREATE TABLE core.risk_assessments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id uuid NOT NULL REFERENCES core.analysis_jobs(id),
    material_code varchar(80) NOT NULL REFERENCES core.materials(code),
    assessed_on date NOT NULL,
    shortage_probability numeric(12,10) CHECK (shortage_probability BETWEEN 0 AND 1),
    UNIQUE (job_id, material_code)
);
CREATE INDEX forecast_runs_material_date_idx ON core.forecast_runs (material_code, as_of);
CREATE INDEX simulation_runs_material_idx ON core.simulation_runs (material_code);
CREATE INDEX risk_assessments_material_date_idx ON core.risk_assessments (material_code, assessed_on);

INSERT INTO core.schema_migrations (version, description)
VALUES ('0002', 'Workbook inventory model, import tracking and additional Core relations');

COMMIT;
