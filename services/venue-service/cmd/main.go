// Package main is the entry point for venue-service.
// It wires together all layers (config, infrastructure, adapters, use-cases, handlers)
// and starts the HTTP server. All dependency injections happen here.
package main

import (
	"context"

	"github.com/SamPariat/roundup/services/venue-service/internal/adapters/cache"
	"github.com/SamPariat/roundup/services/venue-service/internal/adapters/persistence"
	"github.com/SamPariat/roundup/services/venue-service/internal/adapters/places"
	"github.com/SamPariat/roundup/services/venue-service/internal/application"
	"github.com/SamPariat/roundup/services/venue-service/internal/config"
	transporthttp "github.com/SamPariat/roundup/services/venue-service/internal/transport/http"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/cgroup"
	"github.com/SamPariat/roundup/shared/logger"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/postgres"
	"github.com/SamPariat/roundup/shared/server"
	"github.com/SamPariat/roundup/shared/userclient"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// maxCacheEntries bounds the in-process cache, so its memory has a ceiling
// however many distinct searches arrive. An entry is a URL or a few KB of JSON.
const maxCacheEntries = 10_000

// main wires venue-service: Google Places behind an in-process cache,
// Postgres for favorites and history, and user-service for squad membership,
// then serves the routes until shutdown.
func main() {
	cfg := config.Load()
	log := logger.New(api.VenueService, cfg.LogLevel)

	pool, err := postgres.Connect(context.Background(), cfg.PostgresDSN)
	if err != nil {
		log.Fatal("failed to connect to the database", zap.Error(err))
	}

	postgres.Metrics(pool)
	cgroup.Metrics()

	venueRepo := persistence.NewPostgresVenueRepository(pool)

	placeProvider := places.NewGooglePlacesAdapter(places.BaseURL, cfg.GoogleMapsAPIKey)
	venueCache := cache.NewPrometheusCacheAdapter(cache.NewMemoryCacheAdapter(cache.DefaultTTL, maxCacheEntries, log))
	squadDirectory := userclient.NewUserServiceClient(cfg.UserServiceURL)

	venueUC := application.NewVenueUseCase(placeProvider, venueCache)
	favoriteUC := application.NewFavoriteUseCase(venueRepo, squadDirectory, venueUC)
	historyUC := application.NewHistoryUseCase(venueRepo, squadDirectory, venueUC)

	app := fiber.New()
	app.Use(middleware.RequestID(), middleware.Metrics(), middleware.Logging(log, middleware.LogFull), middleware.Recover(log))
	server.Health(app, log, map[string]server.Check{"postgres": pool.Ping})
	server.Metrics(app)
	transporthttp.RegisterRoutes(app, &transporthttp.Handlers{
		Venue:    transporthttp.NewVenueHandler(venueUC, favoriteUC),
		Favorite: transporthttp.NewFavoriteHandler(favoriteUC, venueUC),
		History:  transporthttp.NewHistoryHandler(historyUC, venueUC),
	})

	log.Info("starting "+api.VenueService, zap.String("env", cfg.Env), zap.String("port", cfg.Port))

	if err := server.Run(app, cfg.Host, cfg.Port, log); err != nil {
		log.Error("server exited with error", zap.Error(err))
	}

	pool.Close()
}
