package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	"github.com/emount4/udav-back/internal/features/avatars/domain"
)

var errUploadRequest = apperror.New(apperror.InvalidInput, "INVALID_AVATAR_UPLOAD_REQUEST", "Передайте JSON с contentType и sizeBytes")

type Uploads interface {
	Create(ctx context.Context, ownerID, contentType string, size int64) (domain.SignedUpload, error)
	Confirm(ctx context.Context, ownerID, id string) (domain.Upload, error)
	Read(ctx context.Context, id string) (io.ReadCloser, domain.Upload, error)
}

type Handler struct {
	uploads Uploads
	log     logger.Logger
}

func New(uploads Uploads, log logger.Logger) *Handler {
	return &Handler{uploads: uploads, log: log}
}

func RegisterRoutes(api router.Registrar, h *Handler, access authhttp.AccessVerifier) {
	api.Handle(http.MethodPost, "/me/avatar-uploads", authhttp.RequireAccess(access, h.log, h.create))
	api.Handle(http.MethodPost, "/me/avatar-uploads/{id}/confirm", authhttp.RequireAccess(access, h.log, h.confirm))
	api.Handle(http.MethodGet, "/avatars/{id}", http.HandlerFunc(h.read))
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request, userID string) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		response.WriteError(w, r, h.log, errUploadRequest)
		return
	}
	var input struct {
		ContentType string `json:"contentType"`
		SizeBytes   int64  `json:"sizeBytes"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		response.WriteError(w, r, h.log, errUploadRequest)
		return
	}
	upload, err := h.uploads.Create(r.Context(), userID, input.ContentType, input.SizeBytes)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(struct {
		UploadID  string            `json:"uploadId"`
		ExpiresAt string            `json:"expiresAt"`
		URL       string            `json:"url"`
		Fields    map[string]string `json:"fields"`
	}{upload.ID, response.UTCMillis(upload.ExpiresAt), upload.URL, upload.Fields})
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request, userID string) {
	upload, err := h.uploads.Confirm(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		AssetID     string `json:"assetId"`
		ContentType string `json:"contentType"`
		Width       int    `json:"width"`
		Height      int    `json:"height"`
	}{upload.ID, upload.ContentType, upload.Image.Width, upload.Image.Height})
}

func (h *Handler) read(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	body, upload, err := h.uploads.Read(ctx, r.PathValue("id"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	defer body.Close()
	w.Header().Set("Content-Type", upload.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(upload.SizeBytes, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(15 * time.Second)); err == nil {
		defer controller.SetWriteDeadline(time.Time{})
	} else if !errors.Is(err, http.ErrNotSupported) {
		h.log.Warn(ctx, "Set avatar write deadline", logger.Field{Key: "error", Value: err})
	}
	if _, err := io.Copy(w, body); err != nil && ctx.Err() == nil {
		h.log.Warn(ctx, "Write published avatar", logger.Field{Key: "avatarId", Value: upload.ID}, logger.Field{Key: "error", Value: err})
	}
}
