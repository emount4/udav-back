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
	profileUser        string
	profilePatch       domain.ProfilePatch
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
func (*sessionStub) PublicProfile(_ context.Context, userID string) (domain.PublicProfile, error) {
	return domain.PublicProfile{ID: userID, Name: "Удав"}, nil
}
func (s *sessionStub) UpdateProfile(_ context.Context, userID string, patch domain.ProfilePatch) (domain.Profile, error) {
	s.profileUser, s.profilePatch = userID, patch
	return domain.Profile{ID: userID, Name: "Удав", Version: patch.Version + 1}, nil
}

func TestProfilePatchUsesBearerAndDistinguishesNull(t *testing.T) {
	stub := &sessionStub{}
	log := testsupport.Logger{}
	r := router.New(log)
	api := r.Group("/v1")
	RegisterSessionRoutes(api, api.Group("/auth"), NewSessionHandler(stub, log, nil), stub)
	patch := func(body string, bearer bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "/v1/me", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer {
			req.Header.Set("Authorization", "Bearer access")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const body = `{"version":3,"name":"Удав","avatarAssetId":null}`
	if got := patch(body, false); got.Code != http.StatusUnauthorized || stub.profileUser != "" {
		t.Fatalf("unauthenticated update: %d %s", got.Code, got.Body)
	}
	if got := patch(`{"version":3,"id":"other-user","name":"Удав"}`, true); got.Code != http.StatusBadRequest || stub.profileUser != "" {
		t.Fatalf("accepted ID in the patch body: %d %s", got.Code, got.Body)
	}
	got := patch(body, true)
	var profile domain.Profile
	if err := json.Unmarshal(got.Body.Bytes(), &profile); err != nil || got.Code != http.StatusOK || profile.Version != 4 || profile.ID != "user-id" {
		t.Fatalf("profile patch response: %d %s", got.Code, got.Body)
	}
	p := stub.profilePatch
	if stub.profileUser != "user-id" || p.Version != 3 || !p.Name.Set || p.Name.Value == nil || *p.Name.Value != "Удав" ||
		!p.AvatarAssetID.Set || p.AvatarAssetID.Value != nil || p.Bio.Set || p.StatusID.Set {
		t.Fatalf("incorrect profile patch: %+v", p)
	}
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
