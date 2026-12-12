BEGIN;

ALTER TABLE core.analysis_jobs
    ADD COLUMN idempotency_key varchar(128),
    ADD COLUMN request_fingerprint char(64),
    ADD COLUMN request_wire bytea,
    ADD COLUMN attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 3),
    ADD COLUMN available_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN lease_token uuid,
    ADD COLUMN lease_until timestamptz,
    ADD CHECK ((lease_token IS NULL) = (lease_until IS NULL));

CREATE UNIQUE INDEX analysis_jobs_actor_key_idx
    ON core.analysis_jobs(created_by, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX analysis_jobs_claim_idx
    ON core.analysis_jobs(available_at, created_at) WHERE status IN ('QUEUED', 'RUNNING') AND request_wire IS NOT NULL;

INSERT INTO core.roles (code) VALUES ('ADMIN'), ('ENGINEERING') ON CONFLICT (code) DO NOTHING;
INSERT INTO core.permissions (code) VALUES ('policy:simulate') ON CONFLICT (code) DO NOTHING;
INSERT INTO core.role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM core.roles r CROSS JOIN core.permissions p
WHERE r.code IN ('ADMIN', 'ADIN', 'ENGINEERING') AND p.code IN ('policy:simulate', 'materials:read')
ON CONFLICT DO NOTHING;

INSERT INTO core.schema_migrations (version, description)
VALUES ('0005', 'Analysis idempotency, frozen requests and fenced leases');

COMMIT;
