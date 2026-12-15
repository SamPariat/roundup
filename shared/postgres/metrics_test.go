package postgres

import (
	"testing"

	"github.com/SamPariat/roundup/shared/postgres/postgrestest"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPoolCollector(t *testing.T) {
	// pgxpool.Stat has only unexported fields, so only a real pool can
	// produce one.
	pool := postgrestest.New(t, "postgrestest/testdata/migrations")

	conn, err := pool.Acquire(t.Context())
	require.NoError(t, err)
	conn.Release()

	collector := newPoolCollector(pool)
	reg := prometheus.NewRegistry()
	require.NoError(t, reg.Register(collector))

	assert.Equal(t, 8, testutil.CollectAndCount(collector), "four gauges and four counters")

	families, err := reg.Gather()
	require.NoError(t, err)

	// Each family holds one unlabelled metric, a gauge or a counter; the
	// getter for the other kind returns 0, so the sum is the value.
	values := make(map[string]float64, len(families))
	for _, f := range families {
		m := f.GetMetric()[0]
		values[f.GetName()] = m.GetGauge().GetValue() + m.GetCounter().GetValue()
	}

	assert.GreaterOrEqual(t, values["pgxpool_acquires_total"], 1.0, "the test acquired a connection")
	assert.Positive(t, values["pgxpool_max_conns"])
	assert.Positive(t, values["pgxpool_total_conns"], "the released connection stays in the pool")
	assert.Zero(t, values["pgxpool_acquired_conns"], "the connection was released")
}
