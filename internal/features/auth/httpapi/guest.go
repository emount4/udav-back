package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/google/uuid"
)

type GuestRegistrar interface {
	Register(context.Context, string, string) (domain.GuestSession, error)
}

type GuestHandler struct {
	guests GuestRegistrar
	log    logger.Logger
}

func NewGuestHandler(guests GuestRegistrar, log logger.Logger) *GuestHandler {
	return &GuestHandler{guests: guests, log: log}
}

func RegisterRoutes(routes router.Registrar, handler *GuestHandler) {
	routes.Handle(http.MethodPost, "/guest", http.HandlerFunc(handler.register))
}

var (
	errGuestKey  = apperror.New(apperror.InvalidInput, "INVALID_IDEMPOTENCY_KEY", "Передайте случайный UUIDv4 в Idempotency-Key")
	errGuestBody = apperror.New(apperror.InvalidInput, "INVALID_GUEST_REQUEST", "Передайте JSON с client: android или web")
)

func (h *GuestHandler) register(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || len(keys[0]) != 36 {
		response.WriteError(w, r, h.log, errGuestKey)
		return
	}
	key, err := uuid.Parse(keys[0])
	if err != nil || key.Version() != 4 || key.Variant() != uuid.RFC4122 {
		response.WriteError(w, r, h.log, errGuestKey)
		return
	}

	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		response.WriteError(w, r, h.log, errGuestBody)
		return
	}
	var input struct {
		Client string `json:"client"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil ||
		(input.Client != "android" && input.Client != "web") || decoder.Decode(new(any)) != io.EOF {
		response.WriteError(w, r, h.log, errGuestBody)
		return
	}

	session, err := h.guests.Register(r.Context(), key.String(), input.Client)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	refresh := session.RefreshToken
	if input.Client == "web" {
		http.SetCookie(w, &http.Cookie{
			Name: "udav_refresh", Value: refresh, Path: "/v1/auth",
			Expires: session.SessionExpiresAt, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		refresh = ""
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(struct {
		UserID          string    `json:"userId"`
		Name            string    `json:"name"`
		Rating          int       `json:"rating"`
		AccessToken     string    `json:"accessToken"`
		RefreshToken    string    `json:"refreshToken,omitempty"`
		AccessExpiresAt time.Time `json:"accessExpiresAt"`
		SessionExpires  time.Time `json:"sessionExpiresAt"`
	}{session.UserID, session.Name, session.Rating, session.AccessToken, refresh, session.AccessExpiresAt, session.SessionExpiresAt})
}
