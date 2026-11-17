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
	battleshttp "github.com/emount4/udav-back/internal/features/battles/httpapi"
	battlesrepo "github.com/emount4/udav-back/internal/features/battles/postgres"
	battlesservice "github.com/emount4/udav-back/internal/features/battles/service"
	"github.com/emount4/udav-back/internal/platform/logging"
	"github.com/emount4/udav-back/internal/platform/postgres"
	"github.com/emount4/udav-back/internal/platform/websocket"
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
		authhttp.RegisterRoutes(routes.Group("/v1/auth"), authhttp.NewGuestHandler(guests, logger))
		rooms := battlesservice.NewRooms(battlesrepo.NewRoomStore(database))
		battlesRoutes := routes.Group("/v1/demo")
		battleshttp.RegisterRoutes(battlesRoutes, battleshttp.NewRoomHandler(rooms, logger), guests)
		liveRooms := battlesservice.NewLiveRooms(rooms)
		sockets := websocket.NewUpgrader(settings.Get("ALLOWED_ORIGINS"))
		battleshttp.RegisterLiveRoutes(battlesRoutes, battleshttp.NewLiveHandler(liveRooms, sockets, logger), guests)
		resources = append(resources, liveRooms)
	}
	server := httpserver.New(httpConfig, logger, routes)
	lifecycle.Run(server, logger, resources...)
}
