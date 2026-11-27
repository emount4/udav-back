package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/app/http/testsupport"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

type sessionStub struct {
	client, token, key string
}

func (s *sessionStub) Refresh(_ context.Context, client, token, key string) (domain.GuestSession, error) {
	s.client, s.token, s.key = client, token, key
	return domain.GuestSession{
		UserID: "user-id", AccessToken: "next-access", RefreshToken: "next-refresh",
		SessionExpiresAt: time.Now().Add(time.Hour),
	}, nil
}
func (s *sessionStub) Logout(_ context.Context, client, token string) error {
	s.client, s.token = client, token
	return nil
}
func (*sessionStub) VerifyAccess(context.Context, string) (string, error) { return "user-id", nil }
func (*sessionStub) Profile(_ context.Context, userID string) (domain.Profile, error) {
	return domain.Profile{ID: userID, Name: "Удав", Version: 1}, nil
}

func TestSessionRoutesProtectCookieAndKeepAndroidJSON(t *testing.T) {
	const webOrigin = "https://play.example.com"
	const key = "ec5ee149-32ff-4d4b-a9d7-ada81d4607ad"
	stub := &sessionStub{}
	log := testsupport.Logger{}
	r := router.New(log)
	api := r.Group("/v1")
	RegisterSessionRoutes(api, api.Group("/auth"), NewSessionHandler(stub, log, []string{webOrigin, "https://*.example.com"}), stub)
	request := func(path, body, origin, cookie, idem string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: refreshCookie, Value: cookie})
		}
		if idem != "" {
			req.Header.Set("Idempotency-Key", idem)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	for _, origin := range []string{"", "null", "https://other.example.com", webOrigin + ".evil"} {
		w := request("/v1/auth/refresh", `{"client":"web"}`, origin, "current", key)
		if w.Code != http.StatusForbidden || stub.token != "" {
			t.Fatalf("accepted forbidden Origin %q: %d", origin, w.Code)
		}
	}
	if w := request("/v1/auth/logout", `{"client":"web"}`, "https://other.example.com", "current", ""); w.Code != http.StatusForbidden {
		t.Fatalf("logout accepted forbidden Origin: %d", w.Code)
	}
	w := request("/v1/auth/refresh", `{"client":"web"}`, webOrigin, "current", key)
	cookies := w.Result().Cookies()
	if w.Code != http.StatusOK || stub.client != "web" || stub.token != "current" || stub.key != key ||
		strings.Contains(w.Body.String(), "next-refresh") || len(cookies) != 1 || !cookies[0].Secure ||
		!cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/v1/auth" {
		t.Fatalf("web refresh contract: status %d, response %s", w.Code, w.Body)
	}
	w = request("/v1/auth/refresh", `{"client":"android","refreshToken":"current"}`, "", "", key)
	if w.Code != http.StatusOK || stub.client != "android" || !strings.Contains(w.Body.String(), `"refreshToken":"next-refresh"`) || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("Android refresh contract: status %d, response %s", w.Code, w.Body)
	}
	if w := request("/v1/auth/refresh", `{"client":"android","refreshToken":"current"}`, "", "", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("missing idempotency key accepted: %d", w.Code)
	}
	w = request("/v1/auth/logout", `{"client":"web"}`, webOrigin, "current", "")
	cookies = w.Result().Cookies()
	if w.Code != http.StatusNoContent || len(cookies) != 1 || cookies[0].MaxAge != -1 || !cookies[0].HttpOnly {
		t.Fatalf("web logout contract: status %d, cookies %+v", w.Code, cookies)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("profile without bearer: %d", w.Code)
	}
	req.Header.Set("Authorization", "Bearer access")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var p domain.Profile
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != http.StatusOK || p.ID != "user-id" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("profile response: status %d, response %s", w.Code, w.Body)
	}
}
