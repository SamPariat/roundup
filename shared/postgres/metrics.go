package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// PoolStater is the one thing the pool collector needs from a connection
// pool: a snapshot of its statistics. Depending on it rather than on
// *pgxpool.Pool, which satisfies it, keeps the collector from reaching for
// anything else on the pool.
type PoolStater interface {
	Stat() *pgxpool.Stat
}

// Metrics registers a collector on Prometheus' default registry that reports
// pool's connection counts and acquire statistics on every scrape. There is
// no service label: Prometheus adds the scrape job's name to every series.
//
// Call it from main.go after Connect, not from inside Connect: tests open
// several pools in one process, and a second registration of the same
// metrics on the default registry panics.
func Metrics(pool PoolStater) {
	prometheus.MustRegister(newPoolCollector(pool))
}

// poolCollector turns a pool's statistics into const metrics at scrape time,
// so the numbers are always current and no goroutine polls the pool.
type poolCollector struct {
	pool PoolStater

	acquiredConns    *prometheus.Desc
	idleConns        *prometheus.Desc
	totalConns       *prometheus.Desc
	maxConns         *prometheus.Desc
	acquires         *prometheus.Desc
	emptyAcquires    *prometheus.Desc
	canceledAcquires *prometheus.Desc
	acquireSeconds   *prometheus.Desc
}

// newPoolCollector builds the collector Metrics registers; tests register it
// on their own registry instead of the default one.
func newPoolCollector(pool PoolStater) *poolCollector {
	return &poolCollector{
		pool: pool,
		acquiredConns: prometheus.NewDesc("pgxpool_acquired_conns",
			"Connections currently checked out of the pool.", nil, nil),
		idleConns: prometheus.NewDesc("pgxpool_idle_conns",
			"Connections currently idle in the pool.", nil, nil),
		totalConns: prometheus.NewDesc("pgxpool_total_conns",
			"Connections currently in the pool, acquired, idle or being opened.", nil, nil),
		maxConns: prometheus.NewDesc("pgxpool_max_conns",
			"Most connections the pool may hold.", nil, nil),
		acquires: prometheus.NewDesc("pgxpool_acquires_total",
			"Connections acquired from the pool.", nil, nil),
		emptyAcquires: prometheus.NewDesc("pgxpool_empty_acquires_total",
			"Acquires that waited for a free connection because none was idle.", nil, nil),
		canceledAcquires: prometheus.NewDesc("pgxpool_canceled_acquires_total",
			"Acquires abandoned because their context was cancelled.", nil, nil),
		acquireSeconds: prometheus.NewDesc("pgxpool_acquire_seconds_total",
			"Time spent acquiring connections from the pool.", nil, nil),
	}
}

// Describe sends the descriptor of every metric the collector reports.
func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{
		c.acquiredConns, c.idleConns, c.totalConns, c.maxConns,
		c.acquires, c.emptyAcquires, c.canceledAcquires, c.acquireSeconds,
	} {
		ch <- desc
	}
}

// Collect reads one statistics snapshot, so every metric in a scrape
// describes the pool at the same moment.
func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()

	gauge := func(desc *prometheus.Desc, v int32) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(v))
	}
	counter := func(desc *prometheus.Desc, v float64) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, v)
	}

	gauge(c.acquiredConns, s.AcquiredConns())
	gauge(c.idleConns, s.IdleConns())
	gauge(c.totalConns, s.TotalConns())
	gauge(c.maxConns, s.MaxConns())
	counter(c.acquires, float64(s.AcquireCount()))
	counter(c.emptyAcquires, float64(s.EmptyAcquireCount()))
	counter(c.canceledAcquires, float64(s.CanceledAcquireCount()))
	counter(c.acquireSeconds, s.AcquireDuration().Seconds())
}
