package routers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkflowRoutesRequireSession(t *testing.T) {
	router := New(Config{WorkbookImport: http.NotFoundHandler()})
	for _, tc := range []struct{ method, path string }{
		{"GET", "/jobs/latest"},
		{"GET", "/inventory/movements"},
		{"GET", "/alerts"},
		{"POST", "/alerts/id/read"},
		{"GET", "/tasks"},
		{"GET", "/plans/p/reservations"},
		{"POST", "/plans/p/reservations"},
		{"POST", "/plans/p/reservations/id/release"},
		{"POST", "/plans/p/reservations/id/consume"},
		{"POST", "/recommendations/id/apply-policy"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api/v1"+tc.path, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("expected 401, got %d", w.Code)
			}
		})
	}
}
