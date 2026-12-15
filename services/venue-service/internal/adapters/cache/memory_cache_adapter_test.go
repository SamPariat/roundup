package cache

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/venue-service/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const testTTL = time.Minute

// clock is a controllable time source set as the cache's now, so entries
// expire without sleeping.
type clock struct{ T time.Time }

// Now returns the clock's current time.
func (c *clock) Now() time.Time { return c.T }

// Advance moves the clock forward by d.
func (c *clock) Advance(d time.Duration) { c.T = c.T.Add(d) }

// newTestCache returns a cache holding at most maxEntries, on a clock the test
// moves by hand.
func newTestCache(t *testing.T, maxEntries int) (*MemoryCacheAdapter, *clock) {
	t.Helper()

	clk := &clock{T: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	c := NewMemoryCacheAdapter(testTTL, maxEntries, zap.NewNop())
	c.now = clk.Now

	return c, clk
}

func sampleResult() *domain.SearchResult {
	return &domain.SearchResult{
		Venues:        []domain.Venue{{PlaceID: "abc", Name: "The Rooftop"}},
		NextPageToken: "tok",
	}
}

func sampleDetail() *domain.VenueDetail {
	return &domain.VenueDetail{
		Venue:        domain.Venue{PlaceID: "abc", Name: "The Rooftop"},
		OpeningHours: []string{"Monday: 9am – 11pm"},
	}
}

func TestNearbyHitAndMiss(t *testing.T) {
	m, _ := newTestCache(t, 10)

	got, err := m.GetNearby(t.Context(), "search:1")
	require.NoError(t, err)
	assert.Nil(t, got)

	require.NoError(t, m.SetNearby(t.Context(), "search:1", sampleResult()))

	got, err = m.GetNearby(t.Context(), "search:1")
	require.NoError(t, err)
	assert.Equal(t, sampleResult(), got)

	got, err = m.GetNearby(t.Context(), "search:2")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestDetailHitAndMiss(t *testing.T) {
	m, _ := newTestCache(t, 10)

	got, err := m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Nil(t, got)

	require.NoError(t, m.SetDetail(t.Context(), "abc", sampleDetail()))

	got, err = m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Equal(t, sampleDetail(), got)
}

func TestDetailKeyNeverCollidesWithSearchKey(t *testing.T) {
	m, _ := newTestCache(t, 10)

	require.NoError(t, m.SetNearby(t.Context(), "abc", sampleResult()))

	got, err := m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestPhotoURLsHitAndMissByWidth(t *testing.T) {
	m, _ := newTestCache(t, 10)

	require.NoError(t, m.SetPhotoURLs(t.Context(), map[string]string{"r1": "https://p/1", "r2": "https://p/2"}, 400))

	got, err := m.GetPhotoURLs(t.Context(), []string{"r1", "r2", "r3"}, 400)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"r1": "https://p/1", "r2": "https://p/2"}, got)

	got, err = m.GetPhotoURLs(t.Context(), []string{"r1"}, 800)
	require.NoError(t, err)
	assert.Empty(t, got)

	got, err = m.GetPhotoURLs(t.Context(), nil, 400)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestEntryExpiresAfterTTLAndIsDeletedOnRead(t *testing.T) {
	m, clk := newTestCache(t, 10)

	require.NoError(t, m.SetDetail(t.Context(), "abc", sampleDetail()))
	require.NoError(t, m.SetPhotoURLs(t.Context(), map[string]string{"r1": "https://p/1"}, 400))

	clk.Advance(testTTL - time.Second)

	got, err := m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.NotNil(t, got, "still live just before the TTL")

	clk.Advance(time.Second)

	got, err = m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Nil(t, got, "expired at the TTL")

	urls, err := m.GetPhotoURLs(t.Context(), []string{"r1"}, 400)
	require.NoError(t, err)
	assert.Empty(t, urls)
	assert.Empty(t, m.entries, "expired entries are deleted when read")
}

func TestSetRefreshesTTL(t *testing.T) {
	m, clk := newTestCache(t, 10)

	require.NoError(t, m.SetNearby(t.Context(), "k", sampleResult()))
	clk.Advance(testTTL / 2)
	require.NoError(t, m.SetNearby(t.Context(), "k", sampleResult()))
	clk.Advance(testTTL / 2)

	got, err := m.GetNearby(t.Context(), "k")
	require.NoError(t, err)
	assert.NotNil(t, got)
}

func TestFullCacheEvictsTheEntryThatExpiresSoonest(t *testing.T) {
	m, clk := newTestCache(t, 3)

	for _, key := range []string{"a", "b", "c"} {
		require.NoError(t, m.SetNearby(t.Context(), key, sampleResult()))
		clk.Advance(time.Second)
	}

	require.NoError(t, m.SetNearby(t.Context(), "d", sampleResult()))

	assert.Len(t, m.entries, 3)
	assert.NotContains(t, m.entries, "a", "a expires soonest")

	for _, key := range []string{"b", "c", "d"} {
		assert.Contains(t, m.entries, key)
	}
}

func TestFullCacheDropsExpiredEntriesBeforeEvicting(t *testing.T) {
	m, clk := newTestCache(t, 3)

	require.NoError(t, m.SetNearby(t.Context(), "a", sampleResult()))
	require.NoError(t, m.SetNearby(t.Context(), "b", sampleResult()))
	clk.Advance(testTTL / 2)
	require.NoError(t, m.SetNearby(t.Context(), "c", sampleResult()))
	clk.Advance(testTTL / 2)

	require.NoError(t, m.SetNearby(t.Context(), "d", sampleResult()))

	assert.Len(t, m.entries, 2, "both expired entries go, not just one")
	assert.Contains(t, m.entries, "c")
	assert.Contains(t, m.entries, "d")
}

func TestOverwritingAKeyInAFullCacheEvictsNothing(t *testing.T) {
	m, _ := newTestCache(t, 2)

	require.NoError(t, m.SetNearby(t.Context(), "a", sampleResult()))
	require.NoError(t, m.SetNearby(t.Context(), "b", sampleResult()))
	require.NoError(t, m.SetNearby(t.Context(), "a", sampleResult()))

	assert.Len(t, m.entries, 2)
	assert.Contains(t, m.entries, "b")
}

func TestReturnedValuesAreIndependentCopies(t *testing.T) {
	m, _ := newTestCache(t, 10)

	stored := sampleResult()
	require.NoError(t, m.SetNearby(t.Context(), "k", stored))
	stored.Venues[0].Name = "changed after Set"

	first, err := m.GetNearby(t.Context(), "k")
	require.NoError(t, err)

	first.Venues[0].Name = "changed after Get"
	first.NextPageToken = "changed"

	second, err := m.GetNearby(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, sampleResult(), second)

	require.NoError(t, m.SetDetail(t.Context(), "abc", sampleDetail()))

	detail, err := m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)

	detail.OpeningHours[0] = "changed"

	detail, err = m.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Equal(t, sampleDetail(), detail)
}

func TestConcurrentGetAndSet(t *testing.T) {
	m := NewMemoryCacheAdapter(testTTL, 50, zap.NewNop())

	const workers, rounds = 8, 200

	var wg sync.WaitGroup

	for w := range workers {
		wg.Go(func() {
			for i := range rounds {
				key := strconv.Itoa((w*rounds + i) % 100)
				ref := map[string]string{key: "https://p/" + key}

				assert.NoError(t, m.SetNearby(t.Context(), key, sampleResult()))
				assert.NoError(t, m.SetDetail(t.Context(), key, sampleDetail()))
				assert.NoError(t, m.SetPhotoURLs(t.Context(), ref, 400))

				if got, err := m.GetNearby(t.Context(), key); assert.NoError(t, err) && got != nil {
					got.Venues[0].Name = "mutated"
				}

				_, detailErr := m.GetDetail(t.Context(), key)
				_, photoErr := m.GetPhotoURLs(t.Context(), []string{key}, 400)
				assert.NoError(t, errors.Join(detailErr, photoErr))
			}
		})
	}

	wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()

	assert.LessOrEqual(t, len(m.entries), 50)
}
