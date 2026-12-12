package analysis

import (
	"encoding/json"
	"testing"
)

func TestValidatePolicyProposal(t *testing.T) {
	sent := snapshot{correlation: correlation{SchemaVersion: "1.0", RunID: "demo", Hash: "hash", AsOf: "2026-12-01", HorizonMonths: 12, Iterations: 50, Mode: "OPERATING"}, Materials: []material{{Code: "A"}}}
	for _, test := range []struct {
		proposal string
		valid    bool
	}{
		{`{"pp":2,"sm":5,"qty":0}`, true},
		{`{"pp":0,"sm":5}`, false},
		{`{"pp":3,"sm":2}`, false},
		{`{"pp":1,"sm":2147483648}`, false},
		{`{"pp":1.5,"sm":2}`, false},
		{`null`, false},
	} {
		payload, err := json.Marshal(struct {
			correlation
			Results []any `json:"results"`
		}{sent.correlation, []any{map[string]any{"code": "A", "action": "REVIEW_POLICY", "priority": "MEDIUM", "reason_codes": []string{}, "proposal": json.RawMessage(test.proposal)}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := validateResponse(sent, payload); ok != test.valid {
			t.Errorf("proposal %s: accepted=%v", test.proposal, ok)
		}
	}
}
