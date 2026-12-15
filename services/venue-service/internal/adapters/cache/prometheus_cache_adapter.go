package cache

import (
	"context"

	"github.com/SamPariat/roundup/services/venue-service/internal/domain"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Values of the kind label: which lookup the cache answered.
const (
	kindNearby = "nearby"
	kindDetail = "detail"
	kindPhoto  = "photo"
)

// Values of the result label: what the lookup found.
const (
	resultHit   = "hit"
	resultMiss  = "miss"
	resultError = "error"
)

// lookupsTotal is registered on the default registry once, at package init,
// so building more than one adapter (one per test) reuses it instead of
// panicking on a duplicate registration. There is no service label:
// Prometheus adds the scrape job's name to every series.
//
// The name is generic and the cache is a label, so a second service's cache
// adds series to the same metric and dashboards need no new queries.
var lookupsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
	Name:        "cache_lookups_total",
	Help:        "Cache lookups, by cache, kind (nearby, detail, photo) and result (hit, miss, error).",
	ConstLabels: prometheus.Labels{"cache": "venue"},
}, []string{"kind", "result"})

// PrometheusCacheAdapter implements domain.VenueCache by counting the hits,
// misses and errors of the cache it wraps, so the hit rate shows on the
// dashboard whichever store is behind the port. It changes nothing it passes
// through: every call returns exactly what the wrapped cache returned.
type PrometheusCacheAdapter struct {
	next domain.VenueCache
}

// NewPrometheusCacheAdapter constructs a PrometheusCacheAdapter counting the
// lookups of next.
func NewPrometheusCacheAdapter(next domain.VenueCache) *PrometheusCacheAdapter {
	return &PrometheusCacheAdapter{next: next}
}

// GetNearby returns next's cached search page for key, counting the lookup.
func (p *PrometheusCacheAdapter) GetNearby(ctx context.Context, key string) (*domain.SearchResult, error) {
	result, err := p.next.GetNearby(ctx, key)
	lookupsTotal.WithLabelValues(kindNearby, resultOf(result == nil, err)).Inc()

	return result, err
}

// SetNearby passes straight through to next: writes are not lookups.
func (p *PrometheusCacheAdapter) SetNearby(ctx context.Context, key string, result *domain.SearchResult) error {
	return p.next.SetNearby(ctx, key, result)
}

// GetDetail returns next's cached detail for placeID, counting the lookup.
func (p *PrometheusCacheAdapter) GetDetail(ctx context.Context, placeID string) (*domain.VenueDetail, error) {
	detail, err := p.next.GetDetail(ctx, placeID)
	lookupsTotal.WithLabelValues(kindDetail, resultOf(detail == nil, err)).Inc()

	return detail, err
}

// SetDetail passes straight through to next: writes are not lookups.
func (p *PrometheusCacheAdapter) SetDetail(ctx context.Context, placeID string, detail *domain.VenueDetail) error {
	return p.next.SetDetail(ctx, placeID, detail)
}

// GetPhotoURLs returns next's cached URLs of refs at width, counting one
// lookup per reference: a batch is many lookups, and counting it as one would
// hide a partial hit. A failed batch counts every reference as an error.
func (p *PrometheusCacheAdapter) GetPhotoURLs(ctx context.Context, refs []string, width int) (map[string]string, error) {
	urls, err := p.next.GetPhotoURLs(ctx, refs, width)
	if err != nil {
		lookupsTotal.WithLabelValues(kindPhoto, resultError).Add(float64(len(refs)))

		return urls, err
	}

	lookupsTotal.WithLabelValues(kindPhoto, resultHit).Add(float64(len(urls)))
	lookupsTotal.WithLabelValues(kindPhoto, resultMiss).Add(float64(len(refs) - len(urls)))

	return urls, nil
}

// SetPhotoURLs passes straight through to next: writes are not lookups.
func (p *PrometheusCacheAdapter) SetPhotoURLs(ctx context.Context, urls map[string]string, width int) error {
	return p.next.SetPhotoURLs(ctx, urls, width)
}

// resultOf is the result label of a single lookup that found nothing when
// missed is true, following the port's nil, nil miss convention.
func resultOf(missed bool, err error) string {
	switch {
	case err != nil:
		return resultError
	case missed:
		return resultMiss
	default:
		return resultHit
	}
}
