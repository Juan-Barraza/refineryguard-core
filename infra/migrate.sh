#!/bin/sh
set -eu
export PGHOST="$DB_HOST" PGPORT="$DB_PORT" PGDATABASE="$DB_NAME" PGUSER="$DB_USER"
export PGPASSWORD="$DB_PASSWORD" PGSSLMODE="$DB_SSLMODE" PGSSLROOTCERT="$DB_SSLROOTCERT"
export PGCONNECT_TIMEOUT=10

{
  cat <<'SQL'
SELECT pg_advisory_lock(81260449);
CREATE SCHEMA IF NOT EXISTS core;
CREATE TABLE IF NOT EXISTS core.schema_migrations (
  version varchar(32) PRIMARY KEY, description text NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now()
);
SQL
  for file in /app/migrations/*.sql; do
    version="$(basename "$file")"
    version="${version%%_*}"
    printf "SELECT NOT EXISTS(SELECT 1 FROM core.schema_migrations WHERE version='%s') AS pending \\gset\n" "$version"
    printf '\\if :pending\n\\i %s\n\\endif\n' "$file"
  done
  cat <<'SQL'
\getenv app_password APP_DB_PASSWORD
SELECT format('CREATE ROLE rg_app LOGIN PASSWORD %L', :'app_password')
WHERE NOT EXISTS(SELECT FROM pg_roles WHERE rolname='rg_app') \gexec
SELECT format('ALTER ROLE rg_app PASSWORD %L', :'app_password') \gexec
GRANT USAGE ON SCHEMA core TO rg_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA core TO rg_app;
REVOKE INSERT, UPDATE, DELETE ON core.schema_migrations FROM rg_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA core TO rg_app;
SELECT pg_advisory_unlock(81260449);
SQL
} | psql --no-psqlrc -q -v ON_ERROR_STOP=1

if [ -n "${AUTH_DEMO_PASSWORD:-}" ]; then
  exists="$(psql --no-psqlrc -Atq -v ON_ERROR_STOP=1 -v "bootstrap_name=$BOOTSTRAP_USERNAME" <<'SQL'
SELECT EXISTS(SELECT FROM core.users WHERE username=lower(:'bootstrap_name'));
SQL
)"
  if [ "$exists" = f ]; then
    DB_USER=rg_app DB_PASSWORD="$APP_DB_PASSWORD" /app/refineryguard-provision-user \
      -username "$BOOTSTRAP_USERNAME" -name "Administrador" -role ADMIN
  fi
fi
