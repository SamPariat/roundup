package cache

import (
	"context"
	"errors"
	"testing"

	"github.com/SamPariat/roundup/services/venue-service/internal/domain"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errCacheDown = errors.New("cache down")

// stubCache is a domain.VenueCache whose getters return fixed values, and
// whose setters record that they were called.
type stubCache struct {
	nearby    *domain.SearchResult
	detail    *domain.VenueDetail
	photoURLs map[string]string
	err       error

	sets int
}

func (s *stubCache) GetNearby(context.Context, string) (*domain.SearchResult, error) {
	return s.nearby, s.err
}

func (s *stubCache) SetNearby(context.Context, string, *domain.SearchResult) error {
	s.sets++

	return s.err
}

func (s *stubCache) GetDetail(context.Context, string) (*domain.VenueDetail, error) {
	return s.detail, s.err
}

func (s *stubCache) SetDetail(context.Context, string, *domain.VenueDetail) error {
	s.sets++

	return s.err
}

func (s *stubCache) GetPhotoURLs(context.Context, []string, int) (map[string]string, error) {
	return s.photoURLs, s.err
}

func (s *stubCache) SetPhotoURLs(context.Context, map[string]string, int) error {
	s.sets++

	return s.err
}

// lookups reads the current count for kind and result. The counter is
// package-level and shared by every test, so tests assert deltas.
func lookups(kind, result string) float64 {
	return testutil.ToFloat64(lookupsTotal.WithLabelValues(kind, result))
}

// lookupDeltas runs fn and returns how much each result of kind grew.
func lookupDeltas(kind string, fn func()) map[string]float64 {
	results := []string{resultHit, resultMiss, resultError}

	before := make(map[string]float64, len(results))
	for _, r := range results {
		before[r] = lookups(kind, r)
	}

	fn()

	deltas := make(map[string]float64, len(results))
	for _, r := range results {
		deltas[r] = lookups(kind, r) - before[r]
	}

	return deltas
}

func TestPrometheusCacheAdapterGetNearby(t *testing.T) {
	tests := []struct {
		name string
		stub *stubCache
		want map[string]float64
	}{
		{"hit", &stubCache{nearby: sampleResult()}, map[string]float64{resultHit: 1, resultMiss: 0, resultError: 0}},
		{"miss", &stubCache{}, map[string]float64{resultHit: 0, resultMiss: 1, resultError: 0}},
		{"error", &stubCache{err: errCacheDown}, map[string]float64{resultHit: 0, resultMiss: 0, resultError: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewPrometheusCacheAdapter(tt.stub)

			var (
				got *domain.SearchResult
				err error
			)

			deltas := lookupDeltas(kindNearby, func() { got, err = p.GetNearby(t.Context(), "k") })

			assert.Equal(t, tt.want, deltas)
			assert.Same(t, tt.stub.nearby, got, "returns next's value unchanged")
			assert.ErrorIs(t, err, tt.stub.err)
		})
	}
}

func TestPrometheusCacheAdapterGetDetail(t *testing.T) {
	tests := []struct {
		name string
		stub *stubCache
		want map[string]float64
	}{
		{"hit", &stubCache{detail: sampleDetail()}, map[string]float64{resultHit: 1, resultMiss: 0, resultError: 0}},
		{"miss", &stubCache{}, map[string]float64{resultHit: 0, resultMiss: 1, resultError: 0}},
		{"error", &stubCache{err: errCacheDown}, map[string]float64{resultHit: 0, resultMiss: 0, resultError: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewPrometheusCacheAdapter(tt.stub)

			var (
				got *domain.VenueDetail
				err error
			)

			deltas := lookupDeltas(kindDetail, func() { got, err = p.GetDetail(t.Context(), "abc") })

			assert.Equal(t, tt.want, deltas)
			assert.Same(t, tt.stub.detail, got, "returns next's value unchanged")
			assert.ErrorIs(t, err, tt.stub.err)
		})
	}
}

func TestPrometheusCacheAdapterGetPhotoURLsCountsEachReference(t *testing.T) {
	urls := map[string]string{"r1": "https://p/1", "r2": "https://p/2"}
	p := NewPrometheusCacheAdapter(&stubCache{photoURLs: urls})

	var (
		got map[string]string
		err error
	)

	deltas := lookupDeltas(kindPhoto, func() {
		got, err = p.GetPhotoURLs(t.Context(), []string{"r1", "r2", "r3"}, 400)
	})

	require.NoError(t, err)
	assert.Equal(t, urls, got, "returns next's value unchanged")
	assert.Equal(t, map[string]float64{resultHit: 2, resultMiss: 1, resultError: 0}, deltas)
}

func TestPrometheusCacheAdapterGetPhotoURLsErrorCountsEveryReference(t *testing.T) {
	p := NewPrometheusCacheAdapter(&stubCache{err: errCacheDown})

	var err error

	deltas := lookupDeltas(kindPhoto, func() {
		_, err = p.GetPhotoURLs(t.Context(), []string{"r1", "r2", "r3"}, 400)
	})

	require.ErrorIs(t, err, errCacheDown)
	assert.Equal(t, map[string]float64{resultHit: 0, resultMiss: 0, resultError: 3}, deltas)
}

func TestPrometheusCacheAdapterSettersPassThroughUncounted(t *testing.T) {
	stub := &stubCache{err: errCacheDown}
	p := NewPrometheusCacheAdapter(stub)

	zero := map[string]float64{resultHit: 0, resultMiss: 0, resultError: 0}

	for _, kind := range []string{kindNearby, kindDetail, kindPhoto} {
		deltas := lookupDeltas(kind, func() {
			require.ErrorIs(t, p.SetNearby(t.Context(), "k", sampleResult()), errCacheDown)
			require.ErrorIs(t, p.SetDetail(t.Context(), "abc", sampleDetail()), errCacheDown)
			require.ErrorIs(t, p.SetPhotoURLs(t.Context(), map[string]string{"r1": "u"}, 400), errCacheDown)
		})

		assert.Equal(t, zero, deltas, kind)
	}

	assert.Equal(t, 9, stub.sets, "every write reaches next")
}
