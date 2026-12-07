package domain

import "time"

type RoomPhase string

const (
	PhaseWaiting   RoomPhase = "waiting"
	PhaseCountdown RoomPhase = "countdown"
	PhaseActive    RoomPhase = "active"
	PhaseFinished  RoomPhase = "finished"
)

type PlayerState struct {
	UserID     string
	Profile    PlayerProfile
	Connected  bool
	Ready      bool
	Eliminated bool
	Data       any
}

type PlayerProfile struct {
	Name          string  `json:"name,omitempty"`
	AvatarAssetID *string `json:"avatarAssetId,omitempty"`
	AvatarURL     string  `json:"avatarUrl,omitempty"`
}

type RoomState struct {
	RoomID                string
	Phase                 RoomPhase
	Sequence              uint64
	ServerTime            time.Time
	StartsAt              *time.Time
	Players               []PlayerState
	Result                any
	Game                  string
	Mode                  string
	RulesVersion          int
	Capacity              int
	Round                 *RoundState
	LastAcceptedClientSeq uint64
	EventType             string
	EventPayload          any
}

type LiveSession interface {
	Updates() <-chan RoomState
	Done() <-chan struct{}
	Ready()
	Handle(Action) error
	Close()
}

type BattleSubscription struct {
	Peer   LiveSession
	EndsAt time.Time
	Final  *RoomState
}

type BattleResult struct {
	Outcome
	ResultID     string                  `json:"resultId"`
	Game         string                  `json:"game"`
	Mode         string                  `json:"mode"`
	RulesVersion int                     `json:"rulesVersion"`
	FinishReason string                  `json:"finishReason"`
	FinishedAt   time.Time               `json:"finishedAt"`
	Players      []BattleScore           `json:"players"`
	Shake        map[string]ShakeMetrics `json:"-"`
}

type BattleScore struct {
	UserID string `json:"userId"`
	PlayerProfile
	Score        float64 `json:"score"`
	RatingBefore int     `json:"ratingBefore"`
	RatingAfter  int     `json:"ratingAfter"`
	RatingDelta  int     `json:"ratingDelta"`
}
