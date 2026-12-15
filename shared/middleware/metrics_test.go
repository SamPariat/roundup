package middleware

import (
	"errors"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newMeteredApp returns an app with RequestID and Metrics mounted as the
// services mount them. The collectors are global, so tests use routes of
// their own and compare counts before and after a request.
func newMeteredApp() *fiber.App {
	app := fiber.New()
	app.Use(RequestID(), Metrics())

	return app
}

// requestCount is the current value of http_requests_total for the labels.
func requestCount(method, route, status string) float64 {
	return testutil.ToFloat64(requestsTotal.WithLabelValues(method, route, status))
}

// observations is how many requests http_request_duration_seconds has timed
// for the labels.
func observations(t *testing.T, method, route string) uint64 {
	t.Helper()

	for _, m := range gather(t, "http_request_duration_seconds") {
		labels := map[string]string{}
		for _, pair := range m.GetLabel() {
			labels[pair.GetName()] = pair.GetValue()
		}

		if labels["method"] == method && labels["route"] == route {
			return m.GetHistogram().GetSampleCount()
		}
	}

	return 0
}

// gather returns the series of the named metric on the default registry.
func gather(t *testing.T, name string) []*dto.Metric {
	t.Helper()

	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)

	for _, family := range families {
		if family.GetName() == name {
			return family.GetMetric()
		}
	}

	return nil
}

// allRequests sums http_requests_total over every series, so a test can
// check a request was not counted under any labels.
func allRequests(t *testing.T) float64 {
	t.Helper()

	var sum float64
	for _, m := range gather(t, "http_requests_total") {
		sum += m.GetCounter().GetValue()
	}

	return sum
}

// send makes a request through app and checks the status the client got.
func send(t *testing.T, app *fiber.App, method, path string, wantStatus int) {
	t.Helper()

	resp, err := app.Test(httptest.NewRequest(method, path, nil))
	require.NoError(t, err)

	assert.Equal(t, wantStatus, resp.StatusCode)
}

func TestMetricsCountsByRoutePattern(t *testing.T) {
	app := newMeteredApp()
	app.Get("/metrics-ok/:id", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	before := requestCount("GET", "/metrics-ok/:id", "200")
	timed := observations(t, "GET", "/metrics-ok/:id")

	send(t, app, "GET", "/metrics-ok/a", fiber.StatusOK)
	send(t, app, "GET", "/metrics-ok/b", fiber.StatusOK)

	assert.InDelta(t, before+2, requestCount("GET", "/metrics-ok/:id", "200"), 0, "both paths count under the pattern")
	assert.Equal(t, timed+2, observations(t, "GET", "/metrics-ok/:id"), "each request is timed")
}

func TestMetricsRecordsServerErrors(t *testing.T) {
	tests := []struct {
		name       string
		handler    fiber.Handler
		wantStatus int
	}{
		{"ResponseError", func(c fiber.Ctx) error {
			return response.Error(c, fiber.StatusInternalServerError, errors.New("db down"))
		}, fiber.StatusInternalServerError},
		{"ReturnedError", func(fiber.Ctx) error {
			return errors.New("unhandled")
		}, fiber.StatusInternalServerError},
		{"ReturnedFiberError", func(fiber.Ctx) error {
			return fiber.ErrBadGateway
		}, fiber.StatusBadGateway},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			route := "/metrics-err/" + tt.name
			status := strconv.Itoa(tt.wantStatus)

			app := newMeteredApp()
			app.Get(route, tt.handler)

			before := requestCount("GET", route, status)
			send(t, app, "GET", route, tt.wantStatus)

			assert.InDelta(t, before+1, requestCount("GET", route, status), 0,
				"the status counted is the one the client got, even when the error handler set it")
		})
	}
}

func TestMetricsLabelsUnmatchedRequests(t *testing.T) {
	app := newMeteredApp()
	app.Get("/metrics-known", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	notFound := requestCount("GET", unmatchedRoute, "404")
	notAllowed := requestCount("POST", unmatchedRoute, "405")
	asGlobalUse := requestCount("GET", "/", "404")

	send(t, app, "GET", "/wp-admin/setup.php", fiber.StatusNotFound)
	send(t, app, "POST", "/metrics-known", fiber.StatusMethodNotAllowed)

	assert.InDelta(t, notFound+1, requestCount("GET", unmatchedRoute, "404"), 0)
	assert.InDelta(t, notAllowed+1, requestCount("POST", unmatchedRoute, "405"), 0)
	assert.InDelta(t, asGlobalUse, requestCount("GET", "/", "404"), 0,
		"not counted under the global middleware's route")
}

func TestMetricsKeepsThePatternOfAMiddlewareThatAnswered(t *testing.T) {
	app := newMeteredApp()
	app.Use("/metrics-guarded", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusUnauthorized)
	})
	app.Get("/metrics-guarded/me", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	before := requestCount("GET", "/metrics-guarded", "401")

	send(t, app, "GET", "/metrics-guarded/me", fiber.StatusUnauthorized)

	assert.InDelta(t, before+1, requestCount("GET", "/metrics-guarded", "401"), 0,
		"a rejection by a group's middleware is traffic for that group, not unmatched")
}

func TestMetricsSkipsTheScrapePath(t *testing.T) {
	app := newMeteredApp()
	app.Get(MetricsPath, func(c fiber.Ctx) error {
		return c.SendString("# scrape")
	})

	before := allRequests(t)

	send(t, app, "GET", MetricsPath, fiber.StatusOK)

	assert.InDelta(t, before, allRequests(t), 0, "scrapes are not counted as traffic")
}
