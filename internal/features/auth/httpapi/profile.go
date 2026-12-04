package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

var errProfileRequest = apperror.New(apperror.InvalidInput, "INVALID_PROFILE_REQUEST", "Передайте JSON с version и изменяемыми полями профиля")

type profileField domain.ProfileField

func (f *profileField) UnmarshalJSON(body []byte) error {
	if err := json.Unmarshal(body, &f.Value); err != nil {
		return fmt.Errorf("decode profile field: %w", err)
	}
	f.Set = true
	return nil
}

type profilePatchRequest struct {
	Version       int64        `json:"version"`
	Name          profileField `json:"name"`
	Bio           profileField `json:"bio"`
	AvatarAssetID profileField `json:"avatarAssetId"`
	StatusID      profileField `json:"statusId"`
}

func (h *SessionHandler) profile(w http.ResponseWriter, r *http.Request, userID string) {
	profile, err := h.sessions.Profile(r.Context(), userID)
	h.writeProfile(w, r, profile, err)
}

func (h *SessionHandler) publicProfile(w http.ResponseWriter, r *http.Request, _ string) {
	profile, err := h.sessions.PublicProfile(r.Context(), r.PathValue("id"))
	h.writeProfile(w, r, profile, err)
}

func (h *SessionHandler) updateProfile(w http.ResponseWriter, r *http.Request, userID string) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		response.WriteError(w, r, h.log, errProfileRequest)
		return
	}
	var input profilePatchRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		response.WriteError(w, r, h.log, errProfileRequest)
		return
	}
	profile, err := h.sessions.UpdateProfile(r.Context(), userID, domain.ProfilePatch{
		Version: input.Version, Name: domain.ProfileField(input.Name), Bio: domain.ProfileField(input.Bio),
		AvatarAssetID: domain.ProfileField(input.AvatarAssetID), StatusID: domain.ProfileField(input.StatusID),
	})
	h.writeProfile(w, r, profile, err)
}

func (h *SessionHandler) writeProfile(w http.ResponseWriter, r *http.Request, profile any, err error) {
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(profile)
}
