BEGIN;

ALTER TABLE core.analysis_jobs ADD COLUMN resource_state jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE FUNCTION core.material_revision(code text) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object(
        'balances', COALESCE((SELECT jsonb_agg(jsonb_build_array(warehouse_id,version,physical_qty,as_of) ORDER BY warehouse_id)
                             FROM core.inventory_balances WHERE material_code=$1),'[]'::jsonb),
        'policy', (SELECT jsonb_build_array(version,pp,sm,valid_from,valid_to,horizon_years)
                   FROM core.stock_policies WHERE material_code=$1 AND is_current)
    )
$$;

CREATE TABLE core.operation_requests (
    actor_id uuid REFERENCES core.users(id),
    key varchar(128),
    fingerprint char(64) NOT NULL,
    response jsonb,
    PRIMARY KEY (actor_id, key)
);

ALTER TABLE core.recommendations ADD COLUMN budget_unit_cost_cop bigint CHECK (budget_unit_cost_cop >= 0);

ALTER TABLE core.purchase_order_items
    ADD COLUMN recommendation_id uuid REFERENCES core.recommendations(id);
CREATE UNIQUE INDEX purchase_item_recommendation_once ON core.purchase_order_items(recommendation_id)
WHERE recommendation_id IS NOT NULL;

ALTER TABLE core.workflow_tasks
    ALTER COLUMN recommendation_id DROP NOT NULL,
    ADD COLUMN delay_incident_id uuid UNIQUE REFERENCES core.delay_incidents(id),
    ADD CHECK ((recommendation_id IS NULL) <> (delay_incident_id IS NULL));
CREATE UNIQUE INDEX delay_incident_one_open_per_order ON core.delay_incidents(purchase_order_id)
WHERE resolved_at IS NULL;

INSERT INTO core.roles (code) VALUES ('PROCUREMENT'), ('MAINTENANCE'), ('MANAGER'), ('AUDITOR')
ON CONFLICT (code) DO NOTHING;
INSERT INTO core.permissions (code) VALUES ('recommendations:read'), ('recommendations:validate'),
    ('recommendations:reject'), ('plans:write'),
    ('purchases:write'), ('purchases:events'), ('inventory:write')
ON CONFLICT (code) DO NOTHING;

INSERT INTO core.role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM (VALUES
    ('ADIN','recommendations:read'),('ENGINEERING','recommendations:read'),('MANAGER','recommendations:read'),
    ('AUDITOR','recommendations:read'),('PROCUREMENT','recommendations:read'),('ADMIN','recommendations:read'),
    ('ENGINEERING','recommendations:validate'),('MANAGER','recommendations:approve'),
    ('ADIN','recommendations:reject'),('ENGINEERING','recommendations:reject'),('MANAGER','recommendations:reject'),
    ('MAINTENANCE','plans:write'),('PROCUREMENT','purchases:write'),('PROCUREMENT','purchases:events'),
    ('WAREHOUSE','purchases:events'),('WAREHOUSE','inventory:write'),
    ('PROCUREMENT','materials:read'),('MAINTENANCE','materials:read'),('MANAGER','materials:read'),('AUDITOR','materials:read')
) AS g(role,permission)
JOIN core.roles r ON r.code=g.role JOIN core.permissions p ON p.code=g.permission
ON CONFLICT DO NOTHING;

INSERT INTO core.schema_migrations (version, description)
VALUES ('0006', 'Operational mutations, approval revisions and role permissions');
COMMIT;
