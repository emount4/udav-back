package httpapi

import (
	"context"
	"net/http"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/logger"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type Leaderboard interface {
	Page(ctx context.Context, userID, cursor, limit string) (domain.LeaderboardPage, error)
}

type LeaderboardHandler struct {
	leaderboard Leaderboard
	log         logger.Logger
}

func NewLeaderboardHandler(leaderboard Leaderboard, log logger.Logger) *LeaderboardHandler {
	return &LeaderboardHandler{leaderboard: leaderboard, log: log}
}

func RegisterLeaderboardRoutes(api router.Registrar, h *LeaderboardHandler, access authhttp.AccessVerifier) {
	api.Handle(http.MethodGet, "/leaderboard", authhttp.RequireAccess(access, h.log, h.page))
}

func (h *LeaderboardHandler) page(w http.ResponseWriter, r *http.Request, userID string) {
	query := r.URL.Query()
	page, err := h.leaderboard.Page(r.Context(), userID, query.Get("cursor"), query.Get("limit"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	writeBattleJSON(w, http.StatusOK, page)
}
