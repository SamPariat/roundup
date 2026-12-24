// Package main is the entry point for the gateway.
// It wires together config, logging, and routing, then starts the HTTP server.
// All dependency injections happen here.
package main

import (
	"github.com/SamPariat/roundup/services/gateway/internal/config"
	gatewaymw "github.com/SamPariat/roundup/services/gateway/internal/middleware"
	transporthttp "github.com/SamPariat/roundup/services/gateway/internal/transport/http"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/cgroup"
	"github.com/SamPariat/roundup/shared/logger"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/server"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

func main() {
	cfg := config.Load()
	log := logger.New(api.Gateway, cfg.LogLevel)

	app := fiber.New(gatewaymw.ClientIPConfig())
	app.Use(middleware.GenerateRequestID(), middleware.Metrics(), middleware.Logging(log, middleware.LogAccess), middleware.Recover(log))
	app.Use(gatewaymw.StripIdentity())
	app.Use(gatewaymw.CORS(cfg.CORSAllowedOrigins))

	// The gateway has no dependency of its own to check; each upstream reports
	// its own readiness.
	server.Health(app, log, nil)

	transporthttp.RegisterRoutes(app, cfg.Upstreams, cfg.JWTPublicKeys, cfg.UpstreamTimeout)

	if cfg.DocsEnabled {
		transporthttp.RegisterDocs(app)
	}

	if cfg.MetricsEnabled {
		cgroup.Metrics()
		server.Metrics(app)
	}

	log.Info("starting "+api.Gateway, zap.String("env", cfg.Env), zap.String("port", cfg.Port),
		zap.Bool("docs", cfg.DocsEnabled), zap.Bool("metrics", cfg.MetricsEnabled))

	if err := server.Run(app, cfg.Host, cfg.Port, log); err != nil {
		log.Error("server exited with error", zap.Error(err))
	}
}
