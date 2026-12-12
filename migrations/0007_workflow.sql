BEGIN;

INSERT INTO core.permissions(code) VALUES ('alerts:read'), ('tasks:read'), ('tasks:monitor'),
    ('reservations:write'), ('reservations:consume'), ('policy:apply')
ON CONFLICT DO NOTHING;

INSERT INTO core.role_permissions(role_id,permission_id)
SELECT r.id,p.id FROM core.roles r CROSS JOIN core.permissions p
WHERE (p.code='alerts:read' AND r.code IN ('ADMIN','ENGINEERING','ADIN','PROCUREMENT','AUDITOR'))
   OR (p.code='tasks:read' AND r.code IN ('PROCUREMENT','ADMIN','AUDITOR'))
   OR (p.code='tasks:monitor' AND r.code IN ('ADMIN','AUDITOR'))
   OR (p.code='reservations:write' AND r.code='MAINTENANCE')
   OR (p.code='reservations:consume' AND r.code='WAREHOUSE')
   OR (p.code='policy:apply' AND r.code='ADIN')
ON CONFLICT DO NOTHING;

CREATE INDEX reservation_plan_status ON core.inventory_reservations(plan_id,status,material_code);
ALTER TABLE core.inventory_reservations
    ADD COLUMN movement_id uuid UNIQUE REFERENCES core.inventory_movements(id);
CREATE INDEX failed_job_owner ON core.analysis_jobs(created_by,completed_at DESC) WHERE status='FAILED';

-- The source UUID (task or failed job) identifies an in-app notification.
-- Reading it is personal and never completes a task or changes a job.
CREATE TABLE core.alert_reads (
    user_id uuid REFERENCES core.users(id) ON DELETE CASCADE,
    alert_id uuid NOT NULL,
    read_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id,alert_id)
);

CREATE FUNCTION core.visible_tasks(viewer uuid, viewer_role text, monitor boolean)
RETURNS TABLE(id uuid, role text, status text, due_on date, created_at timestamptz,
              purchase_order_id text, recommendation_id uuid, reason text)
LANGUAGE sql STABLE AS $$
    SELECT t.id,r.code::text,t.status,t.due_on,t.created_at,d.purchase_order_id::text,t.recommendation_id,d.reason
    FROM core.workflow_tasks t JOIN core.roles r ON r.id=t.role_id
    LEFT JOIN core.delay_incidents d ON d.id=t.delay_incident_id
    WHERE monitor OR (r.code=viewer_role AND (t.assigned_user_id IS NULL OR t.assigned_user_id=viewer))
$$;

CREATE FUNCTION core.visible_alerts(viewer uuid, viewer_role text, monitor boolean)
RETURNS TABLE(id uuid, type text, created_at timestamptz, purchase_order_id text, job_id uuid,
              task_id uuid, message text, error_code text, read_at timestamptz)
LANGUAGE sql STABLE AS $$
    SELECT a.*, ar.read_at FROM (
        SELECT t.id,'PURCHASE_DELAY'::text,t.created_at,t.purchase_order_id,NULL::uuid,t.id,t.reason,NULL::text
        FROM core.visible_tasks(viewer,viewer_role,monitor) t
        WHERE t.status='OPEN' AND t.purchase_order_id IS NOT NULL
        UNION ALL
        SELECT j.id,'JOB_FAILED',j.completed_at,NULL,j.id,NULL,j.error_payload->>'message',j.error_payload->>'code'
        FROM core.analysis_jobs j WHERE j.created_by=viewer::text AND j.status='FAILED'
    ) AS a(id,kind,created_at,po,job,task,message,code)
    LEFT JOIN core.alert_reads ar ON ar.user_id=viewer AND ar.alert_id=a.id
$$;

ALTER TABLE core.recommendations
    ADD COLUMN proposed_pp integer,
    ADD COLUMN proposed_sm integer,
    ADD CHECK ((proposed_pp IS NULL AND proposed_sm IS NULL) OR
        (action='REVIEW_POLICY' AND proposed_pp IS NOT NULL AND proposed_sm IS NOT NULL
         AND proposed_pp>=1 AND proposed_sm>=proposed_pp));

-- Recover only valid proposals from immutable successful jobs predating this migration.
WITH proposals AS (
    SELECT j.id, x->>'code' AS code, x #>> '{proposal,pp}' AS pp, x #>> '{proposal,sm}' AS sm
    FROM core.analysis_jobs j CROSS JOIN LATERAL jsonb_array_elements(j.result_payload->'results') x
    WHERE j.status='SUCCEEDED' AND x->>'action'='REVIEW_POLICY'
)
UPDATE core.recommendations r SET proposed_pp=p.pp::integer,proposed_sm=p.sm::integer
FROM proposals p WHERE r.analysis_job_id=p.id AND r.material_code=p.code AND r.action='REVIEW_POLICY'
AND CASE WHEN p.pp ~ '^[1-9][0-9]{0,9}$' AND p.sm ~ '^[1-9][0-9]{0,9}$'
         THEN p.pp::bigint<=p.sm::bigint AND p.sm::bigint<=2147483647 ELSE false END;

INSERT INTO core.schema_migrations(version,description)
VALUES ('0007','Scoped alerts and tasks, plan reservations and approved policy execution');
COMMIT;
