package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/google/uuid"
)

var (
	errProfileVersion         = apperror.New(apperror.InvalidInput, "INVALID_PROFILE_VERSION", "Поле version должно быть положительным целым числом")
	errProfileVersionConflict = apperror.New(apperror.Conflict, "PROFILE_VERSION_CONFLICT", "Профиль уже изменился")
	errEmptyProfilePatch      = apperror.New(apperror.InvalidInput, "EMPTY_PROFILE_PATCH", "Передайте хотя бы одно изменяемое поле профиля")
	errProfileName            = apperror.New(apperror.InvalidInput, "INVALID_PROFILE_NAME", "Поле name должно содержать от 1 до 24 символов")
	errProfileBio             = apperror.New(apperror.InvalidInput, "INVALID_PROFILE_BIO", "Поле bio должно быть строкой не длиннее 100 символов")
	errProfileAvatar          = apperror.New(apperror.InvalidInput, "INVALID_PROFILE_AVATAR_ASSET_ID", "В поле avatarAssetId указан недоступный аватар")
	errProfileStatus          = apperror.New(apperror.InvalidInput, "INVALID_PROFILE_STATUS_ID", "В поле statusId указан неизвестный статус")
	errProfileNotFound        = apperror.New(apperror.NotFound, "PROFILE_NOT_FOUND", "Профиль не найден")
)

// Идентификаторы закреплены за вариантами оформления из клиентской формы.
var profileAvatars = [...]string{
	"2c18e6bb-f790-5fec-97d4-63de4d3c28eb", // avatar-me
	"b18bb3e4-7cac-5f22-ac54-9d5d1faaf6b2", // sticker-0
	"314165e2-07d6-532c-8361-50001e81c3f7", // sticker-1
}

var profileStatuses = [...]string{"real-udav", "shake", "fast", "memory", "calm", "rematch"}

func (g *Guests) Profile(ctx context.Context, userID string) (domain.Profile, error) {
	profile, err := g.repo.FindProfile(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Profile{}, ErrInvalidAccess
	}
	if err != nil {
		return domain.Profile{}, fmt.Errorf("read profile: %w", err)
	}
	return g.withAvatarURL(profile), nil
}

func (g *Guests) PublicProfile(ctx context.Context, rawID string) (domain.PublicProfile, error) {
	id, err := uuid.Parse(rawID)
	if err != nil || len(rawID) != 36 {
		return domain.PublicProfile{}, errProfileNotFound
	}
	profile, err := g.repo.FindProfile(ctx, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return domain.PublicProfile{}, errProfileNotFound
	}
	if err != nil {
		return domain.PublicProfile{}, fmt.Errorf("read public profile: %w", err)
	}
	profile = g.withAvatarURL(profile)
	return domain.PublicProfile{
		ID: profile.ID, Name: profile.Name, Bio: profile.Bio, AvatarAssetID: profile.AvatarAssetID,
		AvatarURL: profile.AvatarURL, StatusID: profile.StatusID, Rating: profile.Rating, Stats: profile.Stats, Showcase: profile.Showcase,
	}, nil
}

func (g *Guests) UpdateProfile(ctx context.Context, userID string, patch domain.ProfilePatch) (domain.Profile, error) {
	if err := validateProfilePatch(&patch); err != nil {
		return domain.Profile{}, err
	}
	if patch.AvatarAssetID.Set && patch.AvatarAssetID.Value != nil {
		if err := g.checkAvatar(ctx, userID, *patch.AvatarAssetID.Value); err != nil {
			return domain.Profile{}, err
		}
	}
	profile, err := g.repo.UpdateProfile(ctx, userID, patch)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Profile{}, errProfileVersionConflict
	}
	if err != nil {
		return domain.Profile{}, fmt.Errorf("update profile: %w", err)
	}
	return g.withAvatarURL(profile), nil
}

func (g *Guests) checkAvatar(ctx context.Context, userID, id string) error {
	if slices.Contains(profileAvatars[:], id) {
		return nil
	}
	if g.avatars == nil {
		return errProfileAvatar
	}
	owned, err := g.avatars.OwnsAvatar(ctx, userID, id)
	if err != nil {
		return fmt.Errorf("verify profile avatar ownership: %w", err)
	}
	if !owned {
		return errProfileAvatar
	}
	return nil
}

func (g *Guests) withAvatarURL(profile domain.Profile) domain.Profile {
	if g.avatars != nil && profile.AvatarAssetID != nil && !slices.Contains(profileAvatars[:], *profile.AvatarAssetID) {
		profile.AvatarURL = g.avatars.AvatarURL(*profile.AvatarAssetID)
	}
	return profile
}

func validateProfilePatch(patch *domain.ProfilePatch) error {
	if patch.Version <= 0 {
		return errProfileVersion
	}
	if !patch.Name.Set && !patch.Bio.Set && !patch.AvatarAssetID.Set && !patch.StatusID.Set {
		return errEmptyProfilePatch
	}
	if patch.Name.Set {
		if patch.Name.Value == nil {
			return errProfileName
		}
		name := strings.TrimSpace(*patch.Name.Value)
		if name == "" || utf8.RuneCountInString(name) > 24 || strings.ContainsRune(name, 0) {
			return errProfileName
		}
		patch.Name.Value = &name
	}
	if patch.Bio.Set && (patch.Bio.Value == nil || utf8.RuneCountInString(*patch.Bio.Value) > 100 || strings.ContainsRune(*patch.Bio.Value, 0)) {
		return errProfileBio
	}
	if patch.AvatarAssetID.Set && patch.AvatarAssetID.Value != nil {
		raw := *patch.AvatarAssetID.Value
		id, err := uuid.Parse(raw)
		if err != nil || len(raw) != 36 || id == uuid.Nil {
			return errProfileAvatar
		}
		canonical := id.String()
		patch.AvatarAssetID.Value = &canonical
	}
	if patch.StatusID.Set && patch.StatusID.Value != nil && !slices.Contains(profileStatuses[:], *patch.StatusID.Value) {
		return errProfileStatus
	}
	return nil
}
