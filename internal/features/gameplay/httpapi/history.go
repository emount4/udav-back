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

type BattleHistory interface {
	Page(ctx context.Context, userID, cursor, limit string) ([]domain.HistoryEntry, *string, error)
}

type HistoryHandler struct {
	history BattleHistory
	log     logger.Logger
}

func NewHistoryHandler(history BattleHistory, log logger.Logger) *HistoryHandler {
	return &HistoryHandler{history: history, log: log}
}

func RegisterHistoryRoutes(api router.Registrar, h *HistoryHandler, access authhttp.AccessVerifier) {
	api.Handle(http.MethodGet, "/me/battles", authhttp.RequireAccess(access, h.log, h.page))
}

func (h *HistoryHandler) page(w http.ResponseWriter, r *http.Request, userID string) {
	query := r.URL.Query()
	entries, next, err := h.history.Page(r.Context(), userID, query.Get("cursor"), query.Get("limit"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	type item struct {
		domain.HistoryEntry
		FinishedAt string `json:"finishedAt"`
	}
	items := make([]item, 0, len(entries))
	for _, entry := range entries {
		items = append(items, item{HistoryEntry: entry, FinishedAt: response.UTCMillis(entry.FinishedAt)})
	}
	writeBattleJSON(w, http.StatusOK, struct {
		Items      []item  `json:"items"`
		NextCursor *string `json:"nextCursor"`
	}{items, next})
}
