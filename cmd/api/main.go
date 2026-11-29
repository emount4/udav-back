package main

import (
	"context"
	"os"

	"github.com/emount4/udav-back/internal/app/env"
	"github.com/emount4/udav-back/internal/app/http/health"
	"github.com/emount4/udav-back/internal/app/http/router"
	httpserver "github.com/emount4/udav-back/internal/app/http/server"
	"github.com/emount4/udav-back/internal/app/lifecycle"
	"github.com/emount4/udav-back/internal/core/db"
	corelife "github.com/emount4/udav-back/internal/core/lifecycle"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	authrepo "github.com/emount4/udav-back/internal/features/auth/postgres"
	authservice "github.com/emount4/udav-back/internal/features/auth/service"
	"github.com/emount4/udav-back/internal/features/gameplay/games/memory"
	"github.com/emount4/udav-back/internal/features/gameplay/games/reaction"
	"github.com/emount4/udav-back/internal/features/gameplay/games/tryasi"
	gamehttp "github.com/emount4/udav-back/internal/features/gameplay/httpapi"
	gamerepo "github.com/emount4/udav-back/internal/features/gameplay/postgres"
	gameservice "github.com/emount4/udav-back/internal/features/gameplay/service"
	realtimeservice "github.com/emount4/udav-back/internal/features/realtime/service"
	"github.com/emount4/udav-back/internal/platform/logging"
	"github.com/emount4/udav-back/internal/platform/postgres"
	"github.com/emount4/udav-back/internal/platform/websocket"
	"github.com/google/uuid"
)

func main() {
	settings := env.MustRead()

	logConfig := logging.LoadConfig(settings.Get)
	logger, logFile := logging.MustOpen(logConfig, os.Stderr)

	httpConfig := httpserver.MustLoadConfig(settings.Get)

	resources := []corelife.Resource{logFile}
	var database db.Pool
	if dbConfig := postgres.MustLoadConfig(settings.Get); dbConfig.Enabled() {
		pool := postgres.MustOpen(context.Background(), dbConfig)
		resources = append(resources, pool)
		database = pool
	}

	probes := health.New(logger, database)
	routes := router.New(logger)
	health.RegisterRoutes(routes, probes)
	if authConfig := authservice.MustLoadConfig(settings.Get); authConfig.Enabled() {
		if database == nil {
			panic("DATABASE_URL is required for guest authentication")
		}
		guests := authservice.NewGuests(authrepo.NewGuests(database, database), authConfig)
		api := routes.Group("/v1")
		guestRoutes := api.Group("/auth")
		authhttp.RegisterRoutes(guestRoutes, authhttp.NewGuestHandler(guests, logger))
		authhttp.RegisterSessionRoutes(api, guestRoutes, authhttp.NewSessionHandler(guests, logger, httpConfig.AllowedOrigins), guests)
		legacyGame := tryasi.New()
		rooms := gameservice.NewRooms(gamerepo.NewRoomStore(database), legacyGame.Definition())
		gameRoutes := routes.Group("/v1/demo")
		gamehttp.RegisterRoutes(gameRoutes, gamehttp.NewRoomHandler(rooms, logger), guests)
		games, err := gameservice.NewRegistry(legacyGame, tryasi.NewV2(), tryasi.NewV3(), reaction.New(), memory.New())
		if err != nil {
			panic(err)
		}
		liveRooms := gameservice.NewLiveRooms(rooms, legacyGame)
		sockets := websocket.NewUpgrader(settings.Get("ALLOWED_ORIGINS"))
		gamehttp.RegisterLiveRoutes(gameRoutes, gamehttp.NewLiveHandler(liveRooms, sockets, logger), guests)
		runtimeID := uuid.NewString()
		codes := gameservice.NewBattleCodes(gamerepo.NewBattleStore(database, runtimeID), games)
		matches := gamerepo.NewMatches(database, database, runtimeID)
		battles, err := gameservice.OpenBattleRooms(context.Background(), codes, games, matches, logger)
		if err != nil {
			panic(err)
		}
		battleCodesInTx := func(tx db.DBTX) gamehttp.BattleCodes {
			return gameservice.NewBattleCodes(gamerepo.NewBattleStore(tx, runtimeID), games)
		}
		writes := postgres.NewWriteReplays(database)
		gamehttp.RegisterBattleRoutes(api, gamehttp.NewBattleHandler(battleCodesInTx, writes, battles, sockets, logger), guests)
		accounts := realtimeservice.NewAccounts(guests)
		gamehttp.RegisterRealtimeRoutes(api, gamehttp.NewRealtimeHandler(accounts, battles, sockets, httpConfig.AllowedOrigins, logger), guests)
		resources = append(resources, liveRooms, battles, accounts)
	}
	server := httpserver.New(httpConfig, logger, routes)
	lifecycle.Run(server, logger, resources...)
}
