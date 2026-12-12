package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	DB *pgxpool.Pool
}

func (s Store) Enqueue(ctx context.Context, actor, key string, input Start) (Accepted, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return Accepted{}, err
	}
	fingerprint := digest(body)
	accepted, err := s.existing(ctx, actor, key, fingerprint)
	if !errors.Is(err, pgx.ErrNoRows) {
		return accepted, err
	}
	snapshot, wire, err := s.freeze(ctx, input)
	if err != nil {
		return Accepted{}, err
	}
	err = s.DB.QueryRow(ctx, `
		INSERT INTO core.analysis_jobs (run_id, snapshot_hash, as_of, request_payload, request_wire, created_by, idempotency_key, request_fingerprint, resource_state)
		VALUES ($1,$2,$3::text::date,$4::jsonb,$5,$6,$7,$8,$9::jsonb)
		ON CONFLICT (created_by,idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
		RETURNING id::text, created_at
	`, snapshot.RunID, snapshot.Hash, snapshot.AsOf, string(wire), wire, actor, key, fingerprint, string(snapshot.ResourceState)).
		Scan(&accepted.ID, &accepted.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.existing(ctx, actor, key, fingerprint)
	}
	accepted.Status = "QUEUED"
	return accepted, err
}

func (s Store) existing(ctx context.Context, actor, key, fingerprint string) (Accepted, error) {
	job := Accepted{Status: "QUEUED"}
	var previous string
	err := s.DB.QueryRow(ctx, `
		SELECT id::text, created_at, request_fingerprint FROM core.analysis_jobs WHERE created_by=$1 AND idempotency_key=$2
	`, actor, key).Scan(&job.ID, &job.CreatedAt, &previous)
	if err == nil && previous != fingerprint {
		return Accepted{}, ErrConflict
	}
	return job, err
}

func (s Store) Get(ctx context.Context, actor, id string) (Job, error) {
	var job Job
	if id == "latest" {
		err := s.DB.QueryRow(ctx, `SELECT id::text FROM core.analysis_jobs WHERE created_by=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, actor).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return job, ErrNotFound
		}
		if err != nil {
			return job, err
		}
	}
	err := s.DB.QueryRow(ctx, `
		SELECT j.id::text, j.status, j.created_at, j.started_at, j.completed_at, j.version, j.error_payload,
		       CASE WHEN j.status='SUCCEEDED' THEN COALESCE((
		           SELECT jsonb_agg(`+inventory.RecommendationJSON+` ORDER BY r.material_code)
		           FROM core.recommendations r WHERE r.analysis_job_id=j.id
		       ),'[]'::jsonb) END,
            CASE WHEN j.status='SUCCEEDED' THEN COALESCE((
                SELECT jsonb_agg(core.analysis_indicators(x.item) ORDER BY x.ord)
                FROM jsonb_array_elements(j.result_payload->'results') WITH ORDINALITY x(item,ord)
            ),'[]'::jsonb) END, j.as_of::text,
            jsonb_build_object('iterations',j.request_payload->'iterations','seed',j.request_payload->'seed',
            'horizon_months',j.request_payload->'horizon_months','model_version',j.result_payload->'model_version',
            'count',jsonb_array_length(j.request_payload->'materials'))
		FROM core.analysis_jobs j WHERE j.id=$1::text::uuid AND j.created_by=$2
	`, id, actor).Scan(&job.ID, &job.Status, &job.CreatedAt, &job.StartedAt, &job.CompletedAt, &job.Version, &job.Error, &job.Result, &job.Indicators, &job.AsOf, &job.Parameters)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return job, err
}

type claim struct {
	ID       string
	Token    string
	Attempts int
	Wire     []byte
}

func (s Store) claim(ctx context.Context, lease time.Duration) (claim, error) {
	if _, err := s.DB.Exec(ctx, `
		WITH expired AS (
		    SELECT id FROM core.analysis_jobs
		    WHERE status='RUNNING' AND lease_until <= now() AND attempts=3
		    LIMIT 100 FOR UPDATE SKIP LOCKED
		)
		UPDATE core.analysis_jobs j
		SET status='FAILED', completed_at=now(), version=version+1, lease_token=NULL, lease_until=NULL,
		    error_payload=jsonb_build_object('code','JOB_LEASE_EXHAUSTED','message','Se agotaron los intentos del análisis.','request_id',j.run_id)
		FROM expired WHERE j.id=expired.id
	`); err != nil {
		return claim{}, err
	}
	var job claim
	err := s.DB.QueryRow(ctx, `
		WITH next_job AS (
		    SELECT id FROM core.analysis_jobs
		    WHERE request_wire IS NOT NULL AND attempts<3
		      AND ((status='QUEUED' AND available_at <= now()) OR (status='RUNNING' AND lease_until <= now()))
		    ORDER BY available_at, created_at, id
		    LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE core.analysis_jobs j
		SET status='RUNNING', lease_token=gen_random_uuid(), lease_until=now()+$1::bigint*interval '1 millisecond',
		    attempts=attempts+1, started_at=COALESCE(started_at,now()), version=version+1
		FROM next_job WHERE j.id=next_job.id
		RETURNING j.id::text, j.lease_token::text, j.attempts, j.request_wire
	`, lease.Milliseconds()).Scan(&job.ID, &job.Token, &job.Attempts, &job.Wire)
	return job, err
}

func (s Store) fail(ctx context.Context, job claim, failure *failure, delay time.Duration) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE core.analysis_jobs
		SET status=CASE WHEN $3 THEN 'QUEUED' ELSE 'FAILED' END,
		    available_at=now()+$4::bigint*interval '1 millisecond',
		    completed_at=CASE WHEN $3 THEN NULL ELSE now() END,
		    error_payload=CASE WHEN $3 THEN NULL ELSE jsonb_build_object('code',$5::text,'message',$6::text,'request_id',run_id) END,
		    version=version+1, lease_token=NULL, lease_until=NULL
		WHERE id=$1::text::uuid AND status='RUNNING' AND lease_token=$2::text::uuid AND lease_until>now()
	`, job.ID, job.Token, failure.retry && job.Attempts < 3, delay.Milliseconds(), failure.code, failure.message)
	return err
}

func (s Store) complete(ctx context.Context, job claim, payload []byte, results []materialResult) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE core.analysis_jobs SET status='SUCCEEDED', version=version+1, completed_at=now(),
		    result_payload=$3::jsonb, error_payload=NULL, lease_token=NULL, lease_until=NULL
		WHERE id=$1::text::uuid AND status='RUNNING' AND lease_token=$2::text::uuid AND lease_until>now()
	`, job.ID, job.Token, string(payload))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	for _, row := range results {
		if row.Action != "NONE" {
			priority := row.Priority
			if priority == "MEDIUM" {
				priority = "NORMAL"
			}
			reasons, err := json.Marshal(row.Reasons)
			if err != nil {
				return err
			}
			var pp, sm *int64
			if row.Action == "REVIEW_POLICY" {
				pp, sm = &row.Proposal.PP, &row.Proposal.SM
			}
			var quantity int64
			if row.Proposal != nil {
				quantity = row.Proposal.Quantity
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO core.recommendations (analysis_job_id,material_code,action,quantity,due_on,priority,reason_codes,requires_technical,proposed_pp,proposed_sm)
				VALUES ($1::text::uuid,$2,$3,$4,$5::text::date,$6,$7::jsonb,$8,$9,$10)
			`, job.ID, row.Code, row.Action, quantity, row.DueOn, priority, string(reasons), row.RequiresTechnical, pp, sm); err != nil {
				return fmt.Errorf("insert recommendation: %w", err)
			}
		}
		if row.Risk != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO core.risk_assessments (job_id,material_code,assessed_on,shortage_probability)
				SELECT id,$2,as_of,$3 FROM core.analysis_jobs WHERE id=$1::text::uuid
			`, job.ID, row.Code, row.Risk.Probability); err != nil {
				return fmt.Errorf("insert risk assessment: %w", err)
			}
		}
	}
	return tx.Commit(ctx)
}
