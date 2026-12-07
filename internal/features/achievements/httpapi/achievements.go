package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/achievements/domain"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
)

var errShowcaseRequest = apperror.New(apperror.InvalidInput, "INVALID_SHOWCASE_REQUEST", "Передайте JSON с achievementIds и version")

type Achievements interface {
	Collection(ctx context.Context, userID string) (domain.View, error)
	SaveShowcase(ctx context.Context, userID string, showcase domain.Showcase) (domain.Showcase, error)
}

type Handler struct {
	achievements Achievements
	log          logger.Logger
}

func New(achievements Achievements, log logger.Logger) *Handler {
	return &Handler{achievements: achievements, log: log}
}

func RegisterRoutes(api router.Registrar, h *Handler, access authhttp.AccessVerifier) {
	api.Handle(http.MethodGet, "/me/achievements", authhttp.RequireAccess(access, h.log, h.collection))
	api.Handle(http.MethodPut, "/me/showcase", authhttp.RequireAccess(access, h.log, h.saveShowcase))
}

func (h *Handler) collection(w http.ResponseWriter, r *http.Request, userID string) {
	view, err := h.achievements.Collection(r.Context(), userID)
	h.write(w, r, view, err)
}

func (h *Handler) saveShowcase(w http.ResponseWriter, r *http.Request, userID string) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		response.WriteError(w, r, h.log, errShowcaseRequest)
		return
	}
	var input domain.Showcase
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		response.WriteError(w, r, h.log, errShowcaseRequest)
		return
	}
	saved, err := h.achievements.SaveShowcase(r.Context(), userID, input)
	h.write(w, r, saved, err)
}

func (h *Handler) write(w http.ResponseWriter, r *http.Request, data any, err error) {
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}
