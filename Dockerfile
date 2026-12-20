# All five Go services plus a supervisor in one image. Build context must be
# the monorepo root (not a service directory), since the services depend on
# ../../shared via replace directives:
#   docker build -t roundup .
#
# On Render the supervisor is the entrypoint: it starts every service on a
# loopback port and gives Render's PORT to the gateway, the only public one.
# docker-compose runs this same image once per service by overriding the
# entrypoint (e.g. ["/gateway"]).
#
# The image holds no env files and no APP_ENV: set APP_ENV (beta|prod) and each
# service's variables at runtime, or the services refuse to start. The same
# image is promoted from beta to prod unchanged.
#
# Neither stage runs as root: the build stage uses an unprivileged "builder"
# user, and the runtime image is distroless with its built-in "nonroot" user.

FROM golang:1.27.4-alpine AS build
RUN adduser -D -u 10001 builder
USER builder
WORKDIR /home/builder/src

COPY --chown=builder:builder shared ./shared
COPY --chown=builder:builder services ./services

ENV CGO_ENABLED=0
RUN for svc in gateway auth-service user-service event-service venue-service; do \
      (cd services/$svc && go build -trimpath -ldflags="-s -w" -o /home/builder/$svc ./cmd) || exit 1; \
    done
RUN cd shared && go build -trimpath -ldflags="-s -w" -o /home/builder/supervisor ./cmd/supervisor

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /home/builder/gateway /gateway
COPY --from=build /home/builder/auth-service /auth-service
COPY --from=build /home/builder/user-service /user-service
COPY --from=build /home/builder/event-service /event-service
COPY --from=build /home/builder/venue-service /venue-service
COPY --from=build /home/builder/supervisor /supervisor

USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/supervisor"]
