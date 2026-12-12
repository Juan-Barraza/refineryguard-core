BEGIN;

ALTER TABLE core.users ADD COLUMN display_name text;
CREATE UNIQUE INDEX users_username_casefold_key ON core.users (lower(username));

CREATE TABLE core.sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES core.users(id) ON DELETE CASCADE,
    role_id uuid NOT NULL REFERENCES core.roles(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at)
);
CREATE INDEX sessions_user_idx ON core.sessions (user_id);
CREATE INDEX sessions_expiry_idx ON core.sessions (expires_at);

CREATE TABLE core.login_attempts (
    kind text NOT NULL CHECK (kind IN ('account', 'ip')),
    lookup_hash bytea NOT NULL CHECK (octet_length(lookup_hash) = 32),
    attempts integer NOT NULL CHECK (attempts > 0),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (kind, lookup_hash)
);
CREATE INDEX login_attempts_expiry_idx ON core.login_attempts (expires_at);

INSERT INTO core.roles (code) VALUES ('WAREHOUSE'), ('ADIN')
ON CONFLICT (code) DO NOTHING;

INSERT INTO core.permissions (code) VALUES ('materials:read'), ('recommendations:approve')
ON CONFLICT (code) DO NOTHING;

INSERT INTO core.role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM core.roles r CROSS JOIN core.permissions p
WHERE (r.code IN ('WAREHOUSE', 'ADIN') AND p.code = 'materials:read')
   OR (r.code = 'ADIN' AND p.code = 'recommendations:approve')
ON CONFLICT DO NOTHING;

CREATE VIEW core.material_availability AS
SELECT m.code,
       COALESCE(b.quantity, 0) AS stock_on_hand,
       COALESCE(o.quantity, 0) AS in_transit,
       GREATEST(m.updated_at, b.updated_at) AS updated_at
FROM core.materials m
LEFT JOIN (
    SELECT material_code, sum(physical_qty) AS quantity, max(updated_at) AS updated_at
    FROM core.inventory_balances GROUP BY material_code
) b ON b.material_code = m.code
LEFT JOIN (
    SELECT material_code, sum(quantity) AS quantity
    FROM core.open_purchase_quantities GROUP BY material_code
) o ON o.material_code = m.code;

INSERT INTO core.schema_migrations (version, description)
VALUES ('0004', 'Core sessions, login attempts, demo permissions and material availability');

COMMIT;
