package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emount4/udav-back/internal/app/http/request"
	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

const refreshCookie = "udav_refresh"

var (
	errRefreshRequest = apperror.New(apperror.InvalidInput, "INVALID_SESSION_REQUEST", "Передайте JSON с client: android или web")
	errRefreshOrigin  = apperror.New(apperror.Forbidden, "INVALID_AUTH_ORIGIN", "Этот сайт не может изменять сессию")
	errRefreshMissing = apperror.New(apperror.Unauthenticated, "INVALID_REFRESH_TOKEN", "Нужен действующий refresh-токен")
)

type Sessions interface {
	Refresh(ctx context.Context, client, refreshToken, key string) (domain.GuestSession, error)
	Logout(ctx context.Context, client, refreshToken string) error
	Profile(ctx context.Context, userID string) (domain.Profile, error)
}

type SessionHandler struct {
	sessions Sessions
	log      logger.Logger
	origins  map[string]struct{}
}

func NewSessionHandler(sessions Sessions, log logger.Logger, origins []string) *SessionHandler {
	allowed := make(map[string]struct{}, len(origins))
	for _, raw := range origins {
		origin, err := url.Parse(raw)
		if err == nil && (origin.Scheme == "https" || origin.Scheme == "http") && origin.Hostname() != "" &&
			origin.User == nil && origin.Path == "" && !origin.ForceQuery && origin.RawQuery == "" &&
			origin.Fragment == "" && !strings.ContainsAny(raw, "*?#") {
			allowed[raw] = struct{}{}
		}
	}
	return &SessionHandler{sessions: sessions, log: log, origins: allowed}
}

func RegisterSessionRoutes(api, auth router.Registrar, h *SessionHandler, access AccessVerifier) {
	auth.Handle(http.MethodPost, "/refresh", http.HandlerFunc(h.refresh))
	auth.Handle(http.MethodPost, "/logout", http.HandlerFunc(h.logout))
	api.Handle(http.MethodGet, "/me", RequireAccess(access, h.log, h.profile))
}

func (h *SessionHandler) refresh(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	input, err := h.readSession(w, r)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	key, ok := request.IdempotencyKey(r)
	if !ok {
		response.WriteError(w, r, h.log, request.ErrIdempotencyKey)
		return
	}
	if input.Token == "" {
		response.WriteError(w, r, h.log, errRefreshMissing)
		return
	}
	session, err := h.sessions.Refresh(r.Context(), input.Client, input.Token, key)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	writeSession(w, http.StatusOK, input.Client, session)
}

func (h *SessionHandler) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	input, err := h.readSession(w, r)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	if input.Token != "" {
		if err := h.sessions.Logout(r.Context(), input.Client, input.Token); err != nil {
			response.WriteError(w, r, h.log, err)
			return
		}
	}
	if input.Client == "web" {
		http.SetCookie(w, sessionCookie("", time.Unix(1, 0).UTC(), -1))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *SessionHandler) profile(w http.ResponseWriter, r *http.Request, userID string) {
	profile, err := h.sessions.Profile(r.Context(), userID)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(profile)
}

type sessionRequest struct {
	Client string `json:"client"`
	Token  string `json:"refreshToken"`
}

func (h *SessionHandler) readSession(w http.ResponseWriter, r *http.Request) (sessionRequest, error) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return sessionRequest{}, errRefreshRequest
	}
	var input sessionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		return sessionRequest{}, errRefreshRequest
	}
	cookies := r.CookiesNamed(refreshCookie)
	switch input.Client {
	case "android":
		if len(cookies) != 0 {
			return sessionRequest{}, errRefreshRequest
		}
		if input.Token == "" {
			return sessionRequest{}, errRefreshMissing
		}
	case "web":
		origins := r.Header.Values("Origin")
		if len(origins) != 1 {
			return sessionRequest{}, errRefreshOrigin
		}
		if _, allowed := h.origins[origins[0]]; !allowed {
			return sessionRequest{}, errRefreshOrigin
		}
		if input.Token != "" || len(cookies) > 1 {
			return sessionRequest{}, errRefreshRequest
		}
		if len(cookies) == 1 {
			input.Token = cookies[0].Value
		}
	default:
		return sessionRequest{}, errRefreshRequest
	}
	return input, nil
}

func sessionCookie(token string, expires time.Time, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: refreshCookie, Value: token, Path: "/v1/auth", Expires: expires, MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

func writeSession(w http.ResponseWriter, status int, client string, session domain.GuestSession) {
	refresh := session.RefreshToken
	if client == "web" {
		http.SetCookie(w, sessionCookie(refresh, session.SessionExpiresAt, 0))
		refresh = ""
	}
	accessExpiresAt := session.AccessExpiresAt.Format(time.RFC3339Nano)
	sessionExpiresAt := session.SessionExpiresAt.Format(time.RFC3339Nano)
	if status == http.StatusOK {
		accessExpiresAt = response.UTCMillis(session.AccessExpiresAt)
		sessionExpiresAt = response.UTCMillis(session.SessionExpiresAt)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		UserID           string `json:"userId"`
		Name             string `json:"name"`
		Rating           int    `json:"rating"`
		AccessToken      string `json:"accessToken"`
		RefreshToken     string `json:"refreshToken,omitempty"`
		AccessExpiresAt  string `json:"accessExpiresAt"`
		SessionExpiresAt string `json:"sessionExpiresAt"`
	}{session.UserID, session.Name, session.Rating, session.AccessToken, refresh, accessExpiresAt, sessionExpiresAt})
}
