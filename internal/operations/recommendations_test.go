package operations

import (
	"errors"
	"testing"
)

func TestPolicyWorkflow(t *testing.T) {
	pp, sm := 2, 5
	r := recommendation{Action: "REVIEW_POLICY", Technical: true, PP: &pp, SM: &sm}
	for _, tc := range []struct {
		role, action, state, next string
		want                      error
	}{
		{"ADIN", "approve", "PROPOSED", "", ErrConflict},
		{"ENGINEERING", "validate", "PROPOSED", "TECH_VALIDATED", nil},
		{"ADIN", "approve", "TECH_VALIDATED", "ADIN_APPROVED", nil},
		{"ADIN", "apply-policy", "TECH_VALIDATED", "", ErrConflict},
		{"WAREHOUSE", "apply-policy", "ADIN_APPROVED", "", ErrForbidden},
		{"ADIN", "apply-policy", "ADIN_APPROVED", "EXECUTED", nil},
		{"ADIN", "apply-policy", "EXECUTED", "", ErrConflict},
		{"ADIN", "apply-policy", "STALE", "", ErrConflict},
		{"ADIN", "apply-policy", "REJECTED", "", ErrConflict},
	} {
		r.State = tc.state
		got, err := decisionState(tc.role, tc.action, r)
		if got != tc.next || !errors.Is(err, tc.want) {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
	r.State = "ADIN_APPROVED"
	r.PP = nil
	if _, err := decisionState("ADIN", "apply-policy", r); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted missing proposal")
	}
	r.PP = &pp
	r.Action = "BUY"
	if _, err := decisionState("ADIN", "apply-policy", r); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted BUY as a policy change")
	}
}
