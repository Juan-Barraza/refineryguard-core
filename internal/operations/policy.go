package operations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Called under the material and recommendation locks, after the snapshot check.
// PP and SM come exclusively from the approved, frozen Analytics result.
func applyPolicy(ctx context.Context, tx pgx.Tx, actor Actor, rec recommendation, reason string) error {
	var approved, validated bool
	if err := tx.QueryRow(ctx, `
        SELECT coalesce(bool_or(r.code='ADIN' AND a.recommendation_version=$2),false),
               coalesce(bool_or(r.code='ENGINEERING' AND a.recommendation_version=$2-1),false)
        FROM core.recommendation_approvals a JOIN core.roles r ON r.id=a.role_id
        WHERE a.recommendation_id=$1::text::uuid AND a.decision='APPROVED'
    `, rec.ID, rec.Version).Scan(&approved, &validated); err != nil {
		return err
	}
	if !approved || (rec.Technical && !validated) {
		return ErrConflict
	}

	var before, after json.RawMessage
	var today, start string
	var version int
	var changed bool
	err := tx.QueryRow(ctx, `
        SELECT to_jsonb(p),p.valid_from::text,(now() AT TIME ZONE 'America/Bogota')::date::text,
               (p.pp,p.sm) IS DISTINCT FROM ($2::integer,$3::integer)
        FROM core.stock_policies p WHERE p.material_code=$1 AND p.is_current
          AND p.material_class IN ('A','B','C') FOR UPDATE
    `, rec.Material, rec.PP, rec.SM).Scan(&before, &start, &today, &changed)
	if err != nil {
		return err
	}
	if !changed || today < start {
		return fmt.Errorf("%w: propuesta idéntica o vigencia futura", ErrConflict)
	}
	// One row per effective day. Intra-day revisions retain both states in the audit log.
	query := `
        UPDATE core.stock_policies p SET pp=$2,sm=$3,version=$4,suggested_qty=NULL
        WHERE material_code=$1 AND is_current RETURNING to_jsonb(p)`
	if err := tx.QueryRow(ctx, `SELECT max(version)+1 FROM core.stock_policies WHERE material_code=$1`, rec.Material).Scan(&version); err != nil {
		return err
	}
	if start < today {
		query = `
            WITH previous AS (
                UPDATE core.stock_policies SET is_current=false,valid_to=(now() AT TIME ZONE 'America/Bogota')::date-1
                WHERE material_code=$1 AND is_current RETURNING *
            )
            INSERT INTO core.stock_policies AS p (material_code,material_class,version,pp,sm,valid_from,rca,theoretical_pp,horizon_years)
            SELECT material_code,material_class,$4,$2,$3,valid_to+1,rca,theoretical_pp,horizon_years FROM previous
            RETURNING to_jsonb(p)`
	}
	if err := tx.QueryRow(ctx, query, rec.Material, rec.PP, rec.SM, version).Scan(&after); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "apply_policy", "stock_policy", rec.Material, reason, version, before, after)
}
