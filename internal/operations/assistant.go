package operations

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type ChatRequest struct {
	Question string `json:"question"`
	Context  []struct {
		ID    string          `json:"evidence_id"`
		Code  string          `json:"code"`
		Facts json.RawMessage `json:"facts,omitempty"`
	} `json:"context"`
}

type ChatResponse struct {
	Provider    string   `json:"provider"`
	Answer      string   `json:"answer"`
	EvidenceIDs []string `json:"evidence_ids"`
	Warnings    []string `json:"warnings"`
}

type Assistant struct {
	Store    Store
	token    string
	endpoint string
	client   *http.Client
}

func NewAssistant(store Store, address, token string) Assistant {
	result := Assistant{Store: store, token: token}
	base, err := url.Parse(address)
	if err == nil && base.Hostname() != "" && (base.Scheme == "http" || base.Scheme == "https") &&
		base.User == nil && base.RawQuery == "" && base.Fragment == "" && strings.TrimSpace(token) != "" {
		base.Path = strings.TrimRight(base.Path, "/") + "/internal/v1/assistant"
		result.endpoint = base.String()
		result.client = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return result
}

type evidence struct {
	ID       string   `json:"evidence_id"`
	Code     string   `json:"code"`
	Stock    *int64   `json:"stock,omitempty"`
	PP       *int64   `json:"pp,omitempty"`
	SM       *int64   `json:"sm,omitempty"`
	Quantity *int64   `json:"qty,omitempty"`
	Risk     *float64 `json:"p_shortage,omitempty"`
	Reasons  []string `json:"reason_codes"`
	Source   string   `json:"source"`
}

var knownReasons = []string{"POSITION_ABOVE_PP", "REORDER_POINT_REACHED", "OPEN_ORDER_LATE", "PROJECTED_SHORTAGE", "POLICY_CHANGE",
	"NO_FEASIBLE_POLICY", "PLAN_GAP", "PLAN_DEADLINE_PASSED", "CANCELLED_PLAN_LINKED_ORDER", "NO_PLAN_ACTION", "NO_POLICY_ACTION", "NO_DEMAND_HISTORY"}

func (a Assistant) Chat(ctx context.Context, input ChatRequest, includeAnalysis bool) (ChatResponse, error) {
	var result ChatResponse
	if a.client == nil {
		return result, ErrUnavailable
	}
	question := strings.TrimSpace(input.Question)
	if question == "" || !utf8.ValidString(question) || utf8.RuneCountInString(question) > 1000 || len(input.Context) < 1 || len(input.Context) > 16 {
		return result, ErrInvalid
	}
	codes := make([]string, 0, len(input.Context))
	aliases := make(map[string]string, len(input.Context))
	seenIDs, seenCodes := map[string]bool{}, map[string]bool{}
	for i, row := range input.Context {
		if !ValidID(row.ID, 200) || !ValidID(row.Code, 80) || seenIDs[row.ID] || seenCodes[row.Code] {
			return result, ErrInvalid
		}
		seenIDs[row.ID], seenCodes[row.Code] = true, true
		codes = append(codes, row.Code)
		aliases["e"+strconv.Itoa(i+1)] = row.ID
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	rows, err := a.Store.DB.Query(ctx, `
		SELECT m.code,
		       CASE WHEN a.stock_on_hand=trunc(a.stock_on_hand) AND a.stock_on_hand<=1000000000000 THEN a.stock_on_hand::bigint END,
		       p.pp::bigint,p.sm::bigint,
		       CASE WHEN rec.quantity=trunc(rec.quantity) AND rec.quantity<=1000000000000 THEN rec.quantity::bigint END,
		       COALESCE(rec.reason_codes,'[]'::jsonb),risk.shortage_probability::double precision
		FROM unnest($1::text[]) WITH ORDINALITY AS requested(code,ord)
		JOIN core.materials m ON m.code=requested.code JOIN core.material_availability a ON a.code=m.code
		LEFT JOIN core.stock_policies p ON p.material_code=m.code AND p.is_current
		LEFT JOIN LATERAL (SELECT r.quantity,r.reason_codes FROM core.recommendations r
		    WHERE $2 AND r.material_code=m.code AND r.status NOT IN ('STALE','REJECTED')
		    ORDER BY r.created_at DESC,r.id DESC LIMIT 1) rec ON true
		LEFT JOIN LATERAL (SELECT r.shortage_probability FROM core.risk_assessments r WHERE $2 AND r.material_code=m.code
		    ORDER BY r.assessed_on DESC,r.id DESC LIMIT 1) risk ON true
		ORDER BY requested.ord`, codes, includeAnalysis)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	contextRows := make([]evidence, 0, len(codes))
	for rows.Next() {
		row := evidence{Source: "challenge", Reasons: []string{}}
		var reasons []string
		if err := rows.Scan(&row.Code, &row.Stock, &row.PP, &row.SM, &row.Quantity, &reasons, &row.Risk); err != nil {
			return result, err
		}
		row.ID = "e" + strconv.Itoa(len(contextRows)+1)
		for _, reason := range reasons {
			if len(row.Reasons) < 12 && slices.Contains(knownReasons, reason) && !slices.Contains(row.Reasons, reason) {
				row.Reasons = append(row.Reasons, reason)
			}
		}
		contextRows = append(contextRows, row)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(contextRows) != len(codes) {
		return result, ErrInvalid
	}
	requestID := rand.Text()
	body, err := json.Marshal(map[string]any{"schema_version": "1.0", "request_id": requestID, "source": "challenge", "question": question, "context": contextRows})
	if err != nil {
		return result, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return result, ErrUnavailable
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+a.token)
	response, err := a.client.Do(request)
	if err != nil {
		return result, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnprocessableEntity {
		return result, ErrInvalid
	}
	if response.StatusCode != http.StatusOK {
		return result, ErrUnavailable
	}
	const maximum = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(response.Body, maximum+1))
	if err != nil || len(raw) > maximum {
		return result, ErrUnavailable
	}
	var decoded struct {
		ChatResponse
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(raw, &decoded) != nil || decoded.RequestID != requestID ||
		strings.TrimSpace(decoded.Answer) == "" || len(decoded.EvidenceIDs) == 0 || decoded.Warnings == nil {
		return result, ErrUnavailable
	}
	for i, alias := range decoded.EvidenceIDs {
		id, ok := aliases[alias]
		if !ok {
			return result, ErrUnavailable
		}
		decoded.EvidenceIDs[i] = id
		delete(aliases, alias)
	}
	decoded.Provider = response.Header.Get("X-Assistant-Provider")
	switch decoded.Provider {
	case "local", "gemini":
	case "":
		// Analytics releases before provider reporting served challenge evidence locally.
		decoded.Provider = "local"
	default:
		return result, ErrUnavailable
	}
	return decoded.ChatResponse, nil
}
