package middleware

import (
	"errors"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// MetricsPath is where server.Metrics serves the Prometheus scrape endpoint.
// Metrics skips it, so scrapes don't count as traffic.
const MetricsPath = "/metrics"

// unmatchedRoute is the route label for requests no route answered, so a
// scanner probing random paths adds one series rather than one per path.
const unmatchedRoute = "unmatched"

// The collectors are registered on the default registry once, at package
// init, so calling Metrics more than once (one app per test) reuses them
// instead of panicking on a duplicate registration. There is no service
// label: Prometheus adds the scrape job's name to every series.
var (
	requestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "HTTP requests completed, by method, route pattern and status.",
	}, []string{"method", "route", "status"})

	requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "Time to answer an HTTP request, by method and route pattern.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "route"})
)

// Metrics counts and times every request for Prometheus, except scrapes of
// MetricsPath. Register it right after RequestID or GenerateRequestID and
// before Logging, so the time it records covers logging and the handler.
//
// The route label is the registered pattern (e.g. /venues/:placeID), not the
// path, so IDs don't each make a series; a request no route answered is
// labelled "unmatched" (see routeLabel). The status label is the one the
// client gets, even when the handler returned an error (see statusOf).
func Metrics() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Path() == MetricsPath {
			return c.Next()
		}

		start := time.Now()
		err := c.Next()

		// Read after Next: before it, Route is this middleware's own Use route.
		method := c.Method()
		route := routeLabel(c, err)

		requestsTotal.WithLabelValues(method, route, strconv.Itoa(statusOf(c, err))).Inc()
		requestDuration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())

		return err
	}
}

// routeLabel is the route pattern that answered the request. When the router
// ran out of routes (Fiber's ErrNotFound or ErrMethodNotAllowed with no
// endpoint matched), Route still names the last Use route that ran, such as
// "/" for global middleware, which would pass for real traffic; those
// requests are "unmatched" instead. A middleware that answered itself, like
// the gateway's auth group rejecting a token, keeps its own pattern.
func routeLabel(c fiber.Ctx, err error) string {
	if !c.Matched() && (errors.Is(err, fiber.ErrNotFound) || errors.Is(err, fiber.ErrMethodNotAllowed)) {
		return unmatchedRoute
	}

	return c.Route().Path
}

// statusOf is the status the client receives. Fiber runs the error handler
// only after the whole chain has returned, so when err is non-nil the
// response still holds the status from before it (usually 200). The status is
// then the one fiber.DefaultErrorHandler, which every service uses, will
// write: a *fiber.Error's code, else 500.
func statusOf(c fiber.Ctx, err error) int {
	if err == nil {
		return c.Response().StatusCode()
	}

	if fiberErr, ok := errors.AsType[*fiber.Error](err); ok {
		return fiberErr.Code
	}

	return fiber.StatusInternalServerError
}
