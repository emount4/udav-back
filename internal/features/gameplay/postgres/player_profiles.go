package postgres

import (
	"encoding/json"
	"fmt"

	avatardomain "github.com/emount4/udav-back/internal/features/avatars/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type storedPlayerProfile struct {
	domain.PlayerProfile
	Uploaded bool `json:"uploaded"`
}

func (p storedPlayerProfile) publicProfile() domain.PlayerProfile {
	if p.Uploaded && p.AvatarAssetID != nil {
		p.AvatarURL = avatardomain.PublicURL(*p.AvatarAssetID)
	}
	return p.PlayerProfile
}

const battleProfiles = `COALESCE((
	SELECT jsonb_object_agg(p.user_id::text, jsonb_build_object(
		'name', u.name, 'avatarAssetId', u.avatar_asset_id, 'uploaded', a.id IS NOT NULL
	))
	FROM battle_participants p JOIN users u ON u.id = p.user_id
	LEFT JOIN avatar_uploads a ON a.id = u.avatar_asset_id AND a.user_id = u.id AND a.confirmed_at IS NOT NULL
	WHERE p.battle_id = r.id
), '{}'::jsonb)`

func decodePlayerProfiles(data []byte) (map[string]domain.PlayerProfile, error) {
	var stored map[string]storedPlayerProfile
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("decode battle player profiles: %w", err)
	}
	profiles := make(map[string]domain.PlayerProfile, len(stored))
	for id, player := range stored {
		profiles[id] = player.publicProfile()
	}
	return profiles, nil
}
