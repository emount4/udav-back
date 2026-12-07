package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

const profileColumns = `users.id::text, name, bio, avatar_asset_id::text, status_id, rating, version,
	(SELECT jsonb_build_object(
		'total', count(*),
		'wins', count(*) FILTER (WHERE result.payload->>'outcome' = 'win' AND result.payload->>'winnerId' = users.id::text),
		'losses', count(*) FILTER (WHERE result.payload->>'outcome' = 'win' AND result.payload->>'winnerId' <> users.id::text),
		'draws', count(*) FILTER (WHERE result.payload->>'outcome' = 'draw')
	) FROM battle_result_players player JOIN battle_results result ON result.battle_id = player.battle_id
	WHERE player.user_id = users.id AND result.payload->>'outcome' IN ('win', 'draw')),
	COALESCE((SELECT achievement_ids FROM achievement_showcases WHERE user_id = users.id), ARRAY[]::text[])`

func (g *Guests) FindProfile(ctx context.Context, userID string) (domain.Profile, error) {
	const query = `SELECT ` + profileColumns + ` FROM users WHERE id = $1::uuid`
	profile, err := scanProfile(g.query.QueryRow(ctx, query, userID))
	if err != nil {
		return domain.Profile{}, fmt.Errorf("find guest profile: %w", err)
	}
	return profile, nil
}

func (g *Guests) UpdateProfile(ctx context.Context, userID string, patch domain.ProfilePatch) (domain.Profile, error) {
	// Условие по версии исключает перезапись изменений, сделанных после чтения профиля.
	const query = `
		UPDATE users
		SET name = CASE WHEN $3::boolean THEN $4::text ELSE name END,
		    bio = CASE WHEN $5::boolean THEN $6::text ELSE bio END,
		    avatar_asset_id = CASE WHEN $7::boolean THEN $8::uuid ELSE avatar_asset_id END,
		    status_id = CASE WHEN $9::boolean THEN $10::text ELSE status_id END,
		    version = version + 1
		WHERE id = $1::uuid AND version = $2
		RETURNING ` + profileColumns
	profile, err := scanProfile(g.query.QueryRow(ctx, query, userID, patch.Version,
		patch.Name.Set, patch.Name.Value, patch.Bio.Set, patch.Bio.Value,
		patch.AvatarAssetID.Set, patch.AvatarAssetID.Value, patch.StatusID.Set, patch.StatusID.Value,
	))
	if err != nil {
		return domain.Profile{}, fmt.Errorf("update guest profile: %w", err)
	}
	return profile, nil
}

func scanProfile(row db.Row) (domain.Profile, error) {
	var profile domain.Profile
	var stats []byte
	if err := row.Scan(&profile.ID, &profile.Name, &profile.Bio, &profile.AvatarAssetID, &profile.StatusID, &profile.Rating, &profile.Version, &stats, &profile.Showcase); err != nil {
		return domain.Profile{}, fmt.Errorf("scan profile: %w", err)
	}
	if err := json.Unmarshal(stats, &profile.Stats); err != nil {
		return domain.Profile{}, fmt.Errorf("decode profile statistics: %w", err)
	}
	return profile, nil
}
