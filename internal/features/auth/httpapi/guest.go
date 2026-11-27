package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"github.com/emount4/udav-back/internal/app/http/request"
	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/auth/domain"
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

var errGuestBody = apperror.New(apperror.InvalidInput, "INVALID_GUEST_REQUEST", "Передайте JSON с client: android или web")

func (h *GuestHandler) register(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	key, ok := request.IdempotencyKey(r)
	if !ok {
		response.WriteError(w, r, h.log, request.ErrIdempotencyKey)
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

	session, err := h.guests.Register(r.Context(), key, input.Client)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	writeSession(w, http.StatusCreated, input.Client, session)
}
