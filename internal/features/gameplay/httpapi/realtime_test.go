package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/app/http/testsupport"
	"github.com/emount4/udav-back/internal/features/realtime/service"
)

func TestRealtimeRoutesCheckBearerTicketAndOrigin(t *testing.T) {
	log := testsupport.Logger{}
	routes := router.New(log)
	accounts := service.NewAccounts(nil)
	defer accounts.Close()
	RegisterRealtimeRoutes(routes.Group("/v1"), NewRealtimeHandler(accounts, nil, nil, []string{"https://play.example.test"}, log), nil)
	for _, tc := range []struct {
		method, path, origin string
		status               int
		code                 string
	}{
		{http.MethodPost, "/v1/realtime-ticket", "", http.StatusUnauthorized, "INVALID_ACCESS_TOKEN"},
		{http.MethodGet, "/v1/realtime", "https://untrusted.example.test", http.StatusForbidden, "INVALID_REALTIME_ORIGIN"},
		{http.MethodGet, "/v1/realtime", "https://play.example.test", http.StatusUnauthorized, "INVALID_REALTIME_TICKET"},
		{http.MethodGet, "/v1/realtime", "", http.StatusUnauthorized, "INVALID_REALTIME_TICKET"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, req)
		var errorResponse struct{ Error struct{ Code string } }
		err := json.Unmarshal(w.Body.Bytes(), &errorResponse)
		if err != nil || w.Code != tc.status || errorResponse.Error.Code != tc.code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: status %d, body %s", tc.method, tc.path, w.Code, w.Body)
		}
	}
}
