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

// fakeClock is a clock tests move by hand, so entries expire without sleeping.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

// newTestCache returns a cache on a fake clock, closed when the test ends.
func newTestCache(t *testing.T, maxEntries int) (*MemoryCache, *fakeClock) {
	t.Helper()

	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	c := newMemoryCache(testTTL, maxEntries, zap.NewNop(), clock.Now)
	t.Cleanup(c.Close)

	return c, clock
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
	c, _ := newTestCache(t, 10)

	got, err := c.GetNearby(t.Context(), "search:1")
	require.NoError(t, err)
	assert.Nil(t, got)

	require.NoError(t, c.SetNearby(t.Context(), "search:1", sampleResult()))

	got, err = c.GetNearby(t.Context(), "search:1")
	require.NoError(t, err)
	assert.Equal(t, sampleResult(), got)

	got, err = c.GetNearby(t.Context(), "search:2")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestDetailHitAndMiss(t *testing.T) {
	c, _ := newTestCache(t, 10)

	got, err := c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Nil(t, got)

	require.NoError(t, c.SetDetail(t.Context(), "abc", sampleDetail()))

	got, err = c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Equal(t, sampleDetail(), got)
}

func TestDetailKeyNeverCollidesWithSearchKey(t *testing.T) {
	c, _ := newTestCache(t, 10)

	require.NoError(t, c.SetNearby(t.Context(), "abc", sampleResult()))

	got, err := c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestPhotoURLsHitAndMissByWidth(t *testing.T) {
	c, _ := newTestCache(t, 10)

	require.NoError(t, c.SetPhotoURLs(t.Context(), map[string]string{"r1": "https://p/1", "r2": "https://p/2"}, 400))

	got, err := c.GetPhotoURLs(t.Context(), []string{"r1", "r2", "r3"}, 400)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"r1": "https://p/1", "r2": "https://p/2"}, got)

	got, err = c.GetPhotoURLs(t.Context(), []string{"r1"}, 800)
	require.NoError(t, err)
	assert.Empty(t, got)

	got, err = c.GetPhotoURLs(t.Context(), nil, 400)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestEntryExpiresAfterTTLAndIsDeletedOnRead(t *testing.T) {
	c, clock := newTestCache(t, 10)

	require.NoError(t, c.SetDetail(t.Context(), "abc", sampleDetail()))
	require.NoError(t, c.SetPhotoURLs(t.Context(), map[string]string{"r1": "https://p/1"}, 400))

	clock.Advance(testTTL - time.Second)

	got, err := c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.NotNil(t, got, "still live just before the TTL")

	clock.Advance(time.Second)

	got, err = c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Nil(t, got, "expired at the TTL")

	urls, err := c.GetPhotoURLs(t.Context(), []string{"r1"}, 400)
	require.NoError(t, err)
	assert.Empty(t, urls)
	assert.Empty(t, c.entries, "expired entries are deleted when read")
}

func TestSetRefreshesTTL(t *testing.T) {
	c, clock := newTestCache(t, 10)

	require.NoError(t, c.SetNearby(t.Context(), "k", sampleResult()))
	clock.Advance(testTTL / 2)
	require.NoError(t, c.SetNearby(t.Context(), "k", sampleResult()))
	clock.Advance(testTTL / 2)

	got, err := c.GetNearby(t.Context(), "k")
	require.NoError(t, err)
	assert.NotNil(t, got)
}

func TestFullCacheEvictsTheEntryThatExpiresSoonest(t *testing.T) {
	c, clock := newTestCache(t, 3)

	for _, key := range []string{"a", "b", "c"} {
		require.NoError(t, c.SetNearby(t.Context(), key, sampleResult()))
		clock.Advance(time.Second)
	}

	require.NoError(t, c.SetNearby(t.Context(), "d", sampleResult()))

	assert.Len(t, c.entries, 3)
	assert.NotContains(t, c.entries, "a", "a expires soonest")

	for _, key := range []string{"b", "c", "d"} {
		assert.Contains(t, c.entries, key)
	}
}

func TestFullCacheDropsExpiredEntriesBeforeEvicting(t *testing.T) {
	c, clock := newTestCache(t, 3)

	require.NoError(t, c.SetNearby(t.Context(), "a", sampleResult()))
	require.NoError(t, c.SetNearby(t.Context(), "b", sampleResult()))
	clock.Advance(testTTL / 2)
	require.NoError(t, c.SetNearby(t.Context(), "c", sampleResult()))
	clock.Advance(testTTL / 2)

	require.NoError(t, c.SetNearby(t.Context(), "d", sampleResult()))

	assert.Len(t, c.entries, 2, "both expired entries go, not just one")
	assert.Contains(t, c.entries, "c")
	assert.Contains(t, c.entries, "d")
}

func TestOverwritingAKeyInAFullCacheEvictsNothing(t *testing.T) {
	c, _ := newTestCache(t, 2)

	require.NoError(t, c.SetNearby(t.Context(), "a", sampleResult()))
	require.NoError(t, c.SetNearby(t.Context(), "b", sampleResult()))
	require.NoError(t, c.SetNearby(t.Context(), "a", sampleResult()))

	assert.Len(t, c.entries, 2)
	assert.Contains(t, c.entries, "b")
}

func TestReturnedValuesAreIndependentCopies(t *testing.T) {
	c, _ := newTestCache(t, 10)

	stored := sampleResult()
	require.NoError(t, c.SetNearby(t.Context(), "k", stored))
	stored.Venues[0].Name = "changed after Set"

	first, err := c.GetNearby(t.Context(), "k")
	require.NoError(t, err)

	first.Venues[0].Name = "changed after Get"
	first.NextPageToken = "changed"

	second, err := c.GetNearby(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, sampleResult(), second)

	require.NoError(t, c.SetDetail(t.Context(), "abc", sampleDetail()))

	detail, err := c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)

	detail.OpeningHours[0] = "changed"

	detail, err = c.GetDetail(t.Context(), "abc")
	require.NoError(t, err)
	assert.Equal(t, sampleDetail(), detail)
}

func TestConcurrentGetAndSet(t *testing.T) {
	c := NewMemoryCache(testTTL, 50, zap.NewNop())
	t.Cleanup(c.Close)

	const workers, rounds = 8, 200

	var wg sync.WaitGroup

	for w := range workers {
		wg.Go(func() {
			for i := range rounds {
				key := strconv.Itoa((w*rounds + i) % 100)
				ref := map[string]string{key: "https://p/" + key}

				assert.NoError(t, c.SetNearby(t.Context(), key, sampleResult()))
				assert.NoError(t, c.SetDetail(t.Context(), key, sampleDetail()))
				assert.NoError(t, c.SetPhotoURLs(t.Context(), ref, 400))

				if got, err := c.GetNearby(t.Context(), key); assert.NoError(t, err) && got != nil {
					got.Venues[0].Name = "mutated"
				}

				_, detailErr := c.GetDetail(t.Context(), key)
				_, photoErr := c.GetPhotoURLs(t.Context(), []string{key}, 400)
				assert.NoError(t, errors.Join(detailErr, photoErr))
			}
		})
	}

	wg.Wait()

	c.mu.Lock()
	defer c.mu.Unlock()

	assert.LessOrEqual(t, len(c.entries), 50)
}

func TestSweepRemovesExpiredEntries(t *testing.T) {
	clock := &fakeClock{now: time.Now()}
	c := newMemoryCache(time.Millisecond, 10, zap.NewNop(), clock.Now)
	t.Cleanup(c.Close)

	require.NoError(t, c.SetNearby(t.Context(), "k", sampleResult()))
	clock.Advance(time.Hour)

	assert.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		return len(c.entries) == 0
	}, time.Second, time.Millisecond)
}

func TestCloseStopsTheSweep(t *testing.T) {
	c := NewMemoryCache(time.Millisecond, 10, zap.NewNop())

	closed := make(chan struct{})

	go func() {
		c.Close()
		close(closed)
	}()

	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close did not return")
	}

	select {
	case <-c.done:
	default:
		t.Fatal("sweep goroutine still running after Close")
	}
}
