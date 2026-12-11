BEGIN;

CREATE SCHEMA IF NOT EXISTS core;

CREATE TABLE IF NOT EXISTS core.schema_migrations (
    version       varchar(32) PRIMARY KEY,
    description   text NOT NULL,
    applied_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS core.suppliers (
    id            varchar(80) PRIMARY KEY,
    name          text NOT NULL,
    status        varchar(24) NOT NULL DEFAULT 'APPROVED'
                  CHECK (status IN ('APPROVED', 'INACTIVE', 'UNDER_REVIEW')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS core.materials (
    code                  varchar(80) PRIMARY KEY,
    description           text NOT NULL,
    class                 char(1) NOT NULL CHECK (class IN ('A', 'B', 'C', 'D', 'E')),
    unit                  varchar(40) NOT NULL,
    is_new                boolean NOT NULL DEFAULT false,
    installed_quantity    numeric(20, 6) NOT NULL DEFAULT 0 CHECK (installed_quantity >= 0),
    nominal_lead_days     integer CHECK (nominal_lead_days IS NULL OR nominal_lead_days > 0),
    unit_cost_cop         bigint CHECK (unit_cost_cop IS NULL OR unit_cost_cop >= 0),
    supplier_id           varchar(80) REFERENCES core.suppliers(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (code, class)
);

CREATE TABLE IF NOT EXISTS core.inventory_balances (
    material_code    varchar(80) PRIMARY KEY REFERENCES core.materials(code),
    physical_qty     numeric(20, 6) NOT NULL DEFAULT 0 CHECK (physical_qty >= 0),
    as_of             date NOT NULL,
    version           integer NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS core.stock_policies (
    material_code    varchar(80) NOT NULL REFERENCES core.materials(code),
    material_class   char(1) NOT NULL CHECK (material_class IN ('A', 'B', 'C', 'D', 'E')),
    version          integer NOT NULL CHECK (version > 0),
    pp               integer,
    sm               integer,
    valid_from       date NOT NULL,
    valid_to         date,
    is_current       boolean NOT NULL DEFAULT true,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (material_code, version),
    FOREIGN KEY (material_code, material_class) REFERENCES core.materials(code, class),
    CHECK (valid_to IS NULL OR valid_to >= valid_from),
    CHECK (
        (material_class IN ('D', 'E') AND pp IS NULL AND sm IS NULL)
        OR
        (material_class IN ('A', 'B', 'C') AND ((pp IS NULL AND sm IS NULL) OR (pp IS NOT NULL AND sm IS NOT NULL AND pp >= 1 AND sm >= pp)))
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS stock_policies_one_current
    ON core.stock_policies(material_code) WHERE is_current;

CREATE TABLE IF NOT EXISTS core.monthly_history (
    material_code    varchar(80) NOT NULL REFERENCES core.materials(code),
    month            date NOT NULL CHECK (EXTRACT(DAY FROM month) = 1),
    demand           numeric(20, 6) CHECK (demand IS NULL OR demand >= 0),
    consumption      numeric(20, 6) CHECK (consumption IS NULL OR consumption >= 0),
    opening_stock    numeric(20, 6) CHECK (opening_stock IS NULL OR opening_stock >= 0),
    closing_stock    numeric(20, 6) CHECK (closing_stock IS NULL OR closing_stock >= 0),
    receipts         numeric(20, 6) CHECK (receipts IS NULL OR receipts >= 0),
    shortage         numeric(20, 6) CHECK (shortage IS NULL OR shortage >= 0),
    in_transit       numeric(20, 6) CHECK (in_transit IS NULL OR in_transit >= 0),
    pp               integer CHECK (pp IS NULL OR pp >= 1),
    sm               integer CHECK (sm IS NULL OR sm >= 1),
    imported_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (material_code, month)
);

CREATE TABLE IF NOT EXISTS core.purchase_orders (
    id                 varchar(80) PRIMARY KEY,
    supplier_id        varchar(80) NOT NULL REFERENCES core.suppliers(id),
    issued_on          date NOT NULL,
    promised_on        date,
    revised_eta        date,
    received_on        date,
    status             varchar(24) NOT NULL
                       CHECK (status IN ('OPEN', 'PARTIALLY_RECEIVED', 'RECEIVED', 'CANCELLED')),
    version            integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS core.purchase_order_items (
    purchase_order_id    varchar(80) NOT NULL REFERENCES core.purchase_orders(id),
    line_no              integer NOT NULL CHECK (line_no > 0),
    material_code        varchar(80) NOT NULL REFERENCES core.materials(code),
    plan_id              varchar(80),
    quantity_ordered     numeric(20, 6) NOT NULL CHECK (quantity_ordered > 0),
    quantity_received    numeric(20, 6) NOT NULL DEFAULT 0 CHECK (quantity_received >= 0),
    unit_price_cop       bigint CHECK (unit_price_cop IS NULL OR unit_price_cop >= 0),
    nominal_lead_days    integer CHECK (nominal_lead_days IS NULL OR nominal_lead_days > 0),
    PRIMARY KEY (purchase_order_id, line_no),
    CHECK (quantity_received <= quantity_ordered)
);
CREATE INDEX IF NOT EXISTS purchase_order_items_material_idx
    ON core.purchase_order_items(material_code);

CREATE TABLE IF NOT EXISTS core.purchase_order_events (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purchase_order_id   varchar(80) NOT NULL REFERENCES core.purchase_orders(id),
    event_type          varchar(32) NOT NULL
                        CHECK (event_type IN ('PROMISE_REVISED', 'DELAY_REPORTED', 'RECEIPT_RECORDED')),
    occurred_at         timestamptz NOT NULL,
    reason              text NOT NULL,
    actor_id            varchar(160) NOT NULL,
    payload             jsonb NOT NULL DEFAULT '{}'::jsonb,
    idempotency_key     varchar(128) UNIQUE,
    created_at          timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS core.plans (
    id             varchar(80) PRIMARY KEY,
    planned_on     date NOT NULL,
    needed_on      date NOT NULL,
    status         varchar(16) NOT NULL DEFAULT 'ACTIVE'
                   CHECK (status IN ('ACTIVE', 'EXECUTED', 'CANCELLED')),
    executed_on    date,
    cancelled_on   date,
    version        integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (needed_on >= planned_on)
);

CREATE TABLE IF NOT EXISTS core.plan_items (
    plan_id          varchar(80) NOT NULL REFERENCES core.plans(id),
    material_code    varchar(80) NOT NULL REFERENCES core.materials(code),
    quantity         numeric(20, 6) NOT NULL CHECK (quantity > 0),
    PRIMARY KEY (plan_id, material_code)
);

CREATE TABLE IF NOT EXISTS core.analysis_jobs (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id            varchar(128) NOT NULL UNIQUE,
    snapshot_hash     char(64) NOT NULL CHECK (snapshot_hash ~ '^[a-f0-9]{64}$'),
    as_of              date NOT NULL,
    status             varchar(16) NOT NULL DEFAULT 'QUEUED'
                       CHECK (status IN ('QUEUED', 'RUNNING', 'SUCCEEDED', 'FAILED')),
    request_payload    jsonb NOT NULL,
    result_payload     jsonb,
    error_payload      jsonb,
    created_by         varchar(160) NOT NULL,
    version            integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at         timestamptz NOT NULL DEFAULT now(),
    started_at         timestamptz,
    completed_at       timestamptz
);
CREATE INDEX IF NOT EXISTS analysis_jobs_status_created_idx
    ON core.analysis_jobs(status, created_at);

CREATE TABLE IF NOT EXISTS core.recommendations (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    analysis_job_id     uuid REFERENCES core.analysis_jobs(id),
    material_code       varchar(80) NOT NULL REFERENCES core.materials(code),
    action              varchar(24) NOT NULL
                        CHECK (action IN ('BUY', 'EXPEDITE', 'REVIEW_POLICY', 'REVIEW_PLAN', 'NONE')),
    quantity            numeric(20, 6) NOT NULL DEFAULT 0 CHECK (quantity >= 0),
    due_on              date,
    priority            varchar(16) NOT NULL CHECK (priority IN ('CRITICAL', 'HIGH', 'NORMAL', 'LOW')),
    reason_codes        jsonb NOT NULL DEFAULT '[]'::jsonb,
    evidence_ids        jsonb NOT NULL DEFAULT '[]'::jsonb,
    requires_technical  boolean NOT NULL DEFAULT false,
    status              varchar(24) NOT NULL DEFAULT 'PROPOSED'
                        CHECK (status IN ('PROPOSED', 'TECH_VALIDATED', 'ADIN_APPROVED', 'BUDGET_APPROVED', 'EXECUTED', 'REJECTED', 'STALE')),
    version             integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (analysis_job_id, material_code)
);
CREATE INDEX IF NOT EXISTS recommendations_status_priority_idx
    ON core.recommendations(status, priority, created_at);

CREATE TABLE IF NOT EXISTS core.inventory_movements (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    material_code     varchar(80) NOT NULL REFERENCES core.materials(code),
    movement_type     varchar(16) NOT NULL CHECK (movement_type IN ('RECEIPT', 'CONSUMPTION', 'ADJUSTMENT')),
    quantity          numeric(20, 6) NOT NULL CHECK (quantity > 0),
    adjustment_direction varchar(8) CHECK (adjustment_direction IN ('INCREASE', 'DECREASE')),
    purchase_order_id varchar(80) REFERENCES core.purchase_orders(id),
    occurred_at       timestamptz NOT NULL,
    reason            text NOT NULL,
    actor_id          varchar(160) NOT NULL,
    idempotency_key   varchar(128) NOT NULL UNIQUE,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (
        (movement_type = 'ADJUSTMENT' AND adjustment_direction IS NOT NULL)
        OR (movement_type IN ('RECEIPT', 'CONSUMPTION') AND adjustment_direction IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS inventory_movements_material_time_idx
    ON core.inventory_movements(material_code, occurred_at DESC);

CREATE TABLE IF NOT EXISTS core.audit_events (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_id       varchar(160) NOT NULL,
    action         varchar(80) NOT NULL,
    resource_type  varchar(80) NOT NULL,
    resource_id    varchar(160) NOT NULL,
    reason         text,
    occurred_at    timestamptz NOT NULL DEFAULT now(),
    version        integer,
    before_state   jsonb,
    after_state    jsonb,
    request_id     varchar(128)
);
CREATE INDEX IF NOT EXISTS audit_events_resource_time_idx
    ON core.audit_events(resource_type, resource_id, occurred_at DESC);

INSERT INTO core.schema_migrations (version, description)
VALUES ('0001', 'Core base schema for inventory, procurement, plans, analyses and audit')
ON CONFLICT (version) DO NOTHING;

COMMIT;
