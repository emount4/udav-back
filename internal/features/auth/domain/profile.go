package domain

import "context"

type Profile struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Bio           string       `json:"bio"`
	AvatarAssetID *string      `json:"avatarAssetId"`
	AvatarURL     string       `json:"avatarUrl,omitempty"`
	StatusID      *string      `json:"statusId"`
	Rating        int          `json:"rating"`
	Version       int64        `json:"version"`
	Stats         ProfileStats `json:"stats"`
	Showcase      []string     `json:"showcase"`
}

type ProfileStats struct {
	Wins   int64 `json:"wins"`
	Losses int64 `json:"losses"`
	Draws  int64 `json:"draws"`
	Total  int64 `json:"total"`
}

type PublicProfile struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Bio           string       `json:"bio"`
	AvatarAssetID *string      `json:"avatarAssetId"`
	AvatarURL     string       `json:"avatarUrl,omitempty"`
	StatusID      *string      `json:"statusId"`
	Rating        int          `json:"rating"`
	Stats         ProfileStats `json:"stats"`
	Showcase      []string     `json:"showcase"`
}

// Set отличает пропущенное поле от явно переданного null.
type ProfileField struct {
	Set   bool
	Value *string
}

type ProfilePatch struct {
	Version                            int64
	Name, Bio, AvatarAssetID, StatusID ProfileField
}

type ProfileRepository interface {
	FindProfile(ctx context.Context, userID string) (Profile, error)
	UpdateProfile(ctx context.Context, userID string, patch ProfilePatch) (Profile, error)
}

type AvatarCatalog interface {
	OwnsAvatar(ctx context.Context, userID, assetID string) (bool, error)
	AvatarURL(assetID string) string
}
