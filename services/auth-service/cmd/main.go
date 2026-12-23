// Package main is the entry point for auth-service.
// It wires together all layers (config, infrastructure, adapters, use-cases, handlers)
// and starts the HTTP server. All dependency injections happen here.
package main

import (
	"context"

	"github.com/SamPariat/roundup/services/auth-service/internal/adapters/persistence"
	"github.com/SamPariat/roundup/services/auth-service/internal/adapters/sms"
	"github.com/SamPariat/roundup/services/auth-service/internal/adapters/users"
	"github.com/SamPariat/roundup/services/auth-service/internal/application"
	"github.com/SamPariat/roundup/services/auth-service/internal/config"
	transporthttp "github.com/SamPariat/roundup/services/auth-service/internal/transport/http"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/cgroup"
	"github.com/SamPariat/roundup/shared/env"
	"github.com/SamPariat/roundup/shared/logger"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/postgres"
	"github.com/SamPariat/roundup/shared/server"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

func main() {
	cfg := config.Load()
	log := logger.New(api.AuthService, cfg.LogLevel)

	// Only a console sender exists so far; prod needs a real SMS provider.
	if cfg.Env == env.Prod {
		log.Fatal("no SMS provider configured for prod; the console sender is beta-only")
	}

	pool, err := postgres.Connect(context.Background(), cfg.PostgresDSN)
	if err != nil {
		log.Fatal("failed to connect to the database", zap.Error(err))
	}

	postgres.Metrics(pool)
	cgroup.Metrics()

	otpRepo := persistence.NewPostgresOTPRepository(pool)
	sessionRepo := persistence.NewPostgresSessionRepository(pool)
	otpSender := sms.NewConsoleSender(log)
	userDirectory := users.NewUserServiceClient(cfg.UserServiceURL)

	issuer := application.NewTokenIssuer(cfg.JWTPrivateKey, cfg.AccessTokenTTL, cfg.RefreshTokenTTL, cfg.SessionMaxAge)
	otpUC := application.NewOTPUseCase(otpRepo, otpSender, userDirectory, sessionRepo, issuer, cfg.OTPDevCode)
	tokenUC := application.NewTokenUseCase(sessionRepo, issuer)

	app := fiber.New()
	app.Use(middleware.RequestID(), middleware.Metrics(), middleware.Logging(log, middleware.LogFull), middleware.Recover(log))
	server.Health(app, log, map[string]server.Check{"postgres": pool.Ping})
	server.Metrics(app)
	transporthttp.RegisterRoutes(app, &transporthttp.Handlers{
		Auth: transporthttp.NewAuthHandler(otpUC, tokenUC, cfg.CookieSecure),
	})

	log.Info("starting "+api.AuthService, zap.String("env", cfg.Env), zap.String("port", cfg.Port))

	if err := server.Run(app, cfg.Host, cfg.Port, log); err != nil {
		log.Error("server exited with error", zap.Error(err))
	}

	pool.Close()
}
