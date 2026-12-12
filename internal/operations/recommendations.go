package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
	"github.com/jackc/pgx/v5"
)

type Decision struct {
	Reason         string `json:"reason"`
	Version        int    `json:"expected_version"`
	BudgetUnitCost *int64 `json:"approved_unit_cost_cop,omitempty"`
}

type recommendation struct {
	ID, Material, State, Action   string
	Version                       int
	PP, SM                        *int
	Technical, NeedsBudget, Fresh bool
	JSON                          json.RawMessage
}

func readRecommendation(ctx context.Context, tx pgx.Tx, id string) (recommendation, error) {
	var r recommendation
	r.ID = id
	err := tx.QueryRow(ctx, `
		SELECT r.material_code,r.status,r.action,r.version,
		       r.proposed_pp,r.proposed_sm,`+inventory.RequiresTechnical+`,
		       r.action='BUY' AND r.quantity>0,
		       COALESCE(j.resource_state->r.material_code=core.material_revision(r.material_code),false),
		       `+inventory.RecommendationJSON+`
		FROM core.recommendations r
		LEFT JOIN core.analysis_jobs j ON j.id=r.analysis_job_id
		WHERE r.id=$1::text::uuid FOR UPDATE OF r
	`, id).Scan(&r.Material, &r.State, &r.Action, &r.Version, &r.PP, &r.SM, &r.Technical, &r.NeedsBudget, &r.Fresh, &r.JSON)
	return r, err
}

func (s Store) Decide(ctx context.Context, actor Actor, id, action string, input Decision) (json.RawMessage, error) {
	if !validReason(input.Reason) || input.Version < 1 {
		return nil, ErrInvalid
	}
	budget := action == "approve" && actor.Role == "MANAGER"
	if (budget && (input.BudgetUnitCost == nil || *input.BudgetUnitCost < 0 || *input.BudgetUnitCost > 99999999999999)) ||
		(!budget && input.BudgetUnitCost != nil) {
		return nil, ErrInvalid
	}
	stale := false
	result, err := s.write(ctx, actor, "", "", nil, func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
		var material string
		if err := tx.QueryRow(ctx, `SELECT material_code FROM core.recommendations WHERE id=$1::text::uuid`, id).Scan(&material); err != nil {
			return nil, err
		}
		if err := lockMaterial(ctx, tx, material); err != nil {
			return nil, err
		}
		rec, err := readRecommendation(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if rec.Version != input.Version {
			return nil, ErrConflict
		}
		next, err := decisionState(actor.Role, action, rec)
		if err != nil {
			return nil, err
		}
		if action != "reject" && !rec.Fresh {
			stale = true
			after, err := setRecommendation(ctx, tx, id, "STALE")
			if err != nil {
				return nil, err
			}
			return after, audit(ctx, tx, actor, "mark_stale", "recommendation", id, ErrStale.Error(), rec.Version+1, rec.JSON, after)
		}
		if action == "apply-policy" {
			if err := applyPolicy(ctx, tx, actor, rec, input.Reason); err != nil {
				return nil, err
			}
			after, err := setRecommendation(ctx, tx, id, next)
			if err != nil {
				return nil, err
			}
			return after, audit(ctx, tx, actor, action, "recommendation", id, input.Reason, rec.Version+1, rec.JSON, after)
		}
		if action != "reject" {
			var already bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS(SELECT 1 FROM core.recommendation_approvals
				              WHERE recommendation_id=$1::text::uuid AND actor_id=$2::text::uuid)
			`, id, actor.ID).Scan(&already); err != nil {
				return nil, err
			}
			if already {
				return nil, fmt.Errorf("%w: cada etapa requiere un actor distinto", ErrConflict)
			}
		}

		if budget {
			if _, err := tx.Exec(ctx, "UPDATE core.recommendations SET budget_unit_cost_cop=$2 WHERE id=$1::text::uuid", id, *input.BudgetUnitCost); err != nil {
				return nil, err
			}
		}
		after, err := setRecommendation(ctx, tx, id, next)
		if err != nil {
			return nil, err
		}
		decision := "APPROVED"
		if action == "reject" {
			decision = "REJECTED"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO core.recommendation_approvals(recommendation_id,actor_id,role_id,decision,reason,recommendation_version)
			SELECT $1::text::uuid,$2::text::uuid,id,$3,$4,$5 FROM core.roles WHERE code=$6
		`, id, actor.ID, decision, input.Reason, rec.Version+1, actor.Role); err != nil {
			return nil, err
		}
		return after, audit(ctx, tx, actor, action, "recommendation", id, input.Reason, rec.Version+1, rec.JSON, after)
	})
	if err == nil && stale {
		return nil, ErrStale
	}
	return result, err
}

func decisionState(role, action string, r recommendation) (string, error) {
	switch action {
	case "apply-policy":
		if role != "ADIN" {
			return "", ErrForbidden
		}
		if r.State == "ADIN_APPROVED" && r.Action == "REVIEW_POLICY" && r.PP != nil && r.SM != nil {
			return "EXECUTED", nil
		}
	case "validate":
		if role != "ENGINEERING" {
			return "", ErrForbidden
		}
		if r.State == "PROPOSED" && r.Technical {
			return "TECH_VALIDATED", nil
		}
	case "approve":
		switch role {
		case "ADIN":
			if r.State == "TECH_VALIDATED" || (r.State == "PROPOSED" && !r.Technical) {
				return "ADIN_APPROVED", nil
			}
		case "MANAGER":
			if r.State == "ADIN_APPROVED" && r.NeedsBudget {
				return "BUDGET_APPROVED", nil
			}
		default:
			return "", ErrForbidden
		}
	case "reject":
		switch role {
		case "ADIN":
			if r.State == "PROPOSED" || r.State == "TECH_VALIDATED" {
				return "REJECTED", nil
			}
		case "ENGINEERING":
			if r.State == "PROPOSED" && r.Technical {
				return "REJECTED", nil
			}
		case "MANAGER":
			if r.State == "ADIN_APPROVED" && r.NeedsBudget {
				return "REJECTED", nil
			}
		default:
			return "", ErrForbidden
		}
	default:
		return "", ErrInvalid
	}
	return "", ErrConflict
}

func setRecommendation(ctx context.Context, tx pgx.Tx, id, state string) (json.RawMessage, error) {
	var data json.RawMessage
	err := tx.QueryRow(ctx, `
		UPDATE core.recommendations r SET status=$2,version=version+1,updated_at=now()
		WHERE id=$1::text::uuid RETURNING `+inventory.RecommendationJSON, id, state).Scan(&data)
	return data, err
}

func recommendationMissing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: recomendación no encontrada", ErrInvalid)
	}
	return err
}
