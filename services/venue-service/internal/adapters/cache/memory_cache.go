package cache

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/SamPariat/roundup/services/venue-service/internal/domain"
	"go.uber.org/zap"
)

// DefaultTTL is how long cached search results, details and photo URLs stay
// valid. Photo URLs expire on Google's side at a time it doesn't document, so
// they are kept no longer than the results that name them.
const DefaultTTL = 10 * time.Minute

// detailKeyPrefix namespaces detail entries, so a place ID can never collide
// with a search key or a photo key. Bump the version when the cached shape
// changes.
const detailKeyPrefix = "venue:detail:v1:"

// photoKeyPrefix namespaces photo URL entries; the key holds the width and
// the photo reference, venue:photo:v1:{width}:{reference}.
const photoKeyPrefix = "venue:photo:v1:"

// entry is one cached value: its JSON encoding (a plain URL for photos) and
// when it stops being served.
type entry struct {
	value     []byte
	expiresAt time.Time
}

// MemoryCache implements domain.VenueCache in process memory. Values are
// stored as JSON and decoded afresh on every Get, so no two callers ever
// share a value: a caller that mutates its result cannot corrupt the cache or
// race another request. Every entry expires ttl after it is written; a miss,
// expired or absent, is returned as (nil, nil). The cache holds at most
// maxEntries entries, and a background sweep, stopped by Close, drops
// expired ones so memory follows traffic down.
type MemoryCache struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time
	log        *zap.Logger

	mu      sync.Mutex
	entries map[string]entry

	stop chan struct{}
	done chan struct{}
}

// NewMemoryCache returns a MemoryCache whose entries live for ttl, holding at
// most maxEntries of them, and starts its sweep, which runs every ttl until
// Close. ttl and maxEntries must be positive.
func NewMemoryCache(ttl time.Duration, maxEntries int, log *zap.Logger) *MemoryCache {
	return newMemoryCache(ttl, maxEntries, log, time.Now)
}

// newMemoryCache is NewMemoryCache with the clock injected, so tests can
// expire entries without sleeping. The clock is set before the sweep starts,
// so the sweep never races a later assignment.
func newMemoryCache(ttl time.Duration, maxEntries int, log *zap.Logger, now func() time.Time) *MemoryCache {
	c := &MemoryCache{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        now,
		log:        log,
		entries:    make(map[string]entry, maxEntries),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}

	go c.sweep()

	return c
}

// Close stops the sweep and waits for it to exit. Call it once, after the
// server has stopped serving; the cache must not be used afterwards.
func (c *MemoryCache) Close() {
	close(c.stop)
	<-c.done
}

// GetNearby returns the cached search page for key, or nil, nil on a miss.
func (c *MemoryCache) GetNearby(_ context.Context, key string) (*domain.SearchResult, error) {
	val, ok := c.get(key)
	if !ok {
		return nil, nil
	}

	var result domain.SearchResult
	if err := json.Unmarshal(val, &result); err != nil {
		c.log.Warn("failed to unmarshal nearby venues", zap.String("key", key), zap.Error(err))

		return nil, err
	}

	return &result, nil
}

// SetNearby stores result's JSON encoding under key.
func (c *MemoryCache) SetNearby(_ context.Context, key string, result *domain.SearchResult) error {
	val, err := json.Marshal(result)
	if err != nil {
		c.log.Warn("failed to marshal nearby venues", zap.String("key", key), zap.Error(err))

		return err
	}

	c.mu.Lock()
	c.set(key, val)
	c.mu.Unlock()

	return nil
}

// GetDetail returns the cached detail for placeID, or nil, nil on a miss.
func (c *MemoryCache) GetDetail(_ context.Context, placeID string) (*domain.VenueDetail, error) {
	val, ok := c.get(detailKeyPrefix + placeID)
	if !ok {
		return nil, nil
	}

	var detail domain.VenueDetail
	if err := json.Unmarshal(val, &detail); err != nil {
		c.log.Warn("failed to unmarshal venue detail", zap.String("placeID", placeID), zap.Error(err))

		return nil, err
	}

	return &detail, nil
}

// SetDetail stores detail's JSON encoding under placeID.
func (c *MemoryCache) SetDetail(_ context.Context, placeID string, detail *domain.VenueDetail) error {
	val, err := json.Marshal(detail)
	if err != nil {
		c.log.Warn("failed to marshal venue detail", zap.String("placeID", placeID), zap.Error(err))

		return err
	}

	c.mu.Lock()
	c.set(detailKeyPrefix+placeID, val)
	c.mu.Unlock()

	return nil
}

// GetPhotoURLs returns the cached URLs of refs at width, by reference; a miss
// is left out of the map.
func (c *MemoryCache) GetPhotoURLs(_ context.Context, refs []string, width int) (map[string]string, error) {
	urls := make(map[string]string, len(refs))

	for _, ref := range refs {
		if val, ok := c.get(photoKey(ref, width)); ok {
			urls[ref] = string(val)
		}
	}

	return urls, nil
}

// SetPhotoURLs stores each URL under its reference and width. A URL is a
// string, so it is stored as is rather than JSON-encoded.
func (c *MemoryCache) SetPhotoURLs(_ context.Context, urls map[string]string, width int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	for ref, url := range urls {
		c.set(photoKey(ref, width), []byte(url))
	}

	return nil
}

// get returns the bytes stored under key, deleting the entry if it has
// expired. Stored bytes are replaced, never written to, so the caller may
// read them after the lock is released.
func (c *MemoryCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}

	if !c.now().Before(e.expiresAt) {
		delete(c.entries, key)

		return nil, false
	}

	return e.value, true
}

// set stores val under key for ttl, making room first if the cache is full.
// Overwriting a key never evicts another. The caller holds c.mu.
func (c *MemoryCache) set(key string, val []byte) {
	now := c.now()

	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
		c.removeExpired(now)

		if len(c.entries) >= c.maxEntries {
			c.evictSoonestExpiring()
		}
	}

	c.entries[key] = entry{value: val, expiresAt: now.Add(c.ttl)}
}

// removeExpired deletes every entry that has expired by now. The caller
// holds c.mu.
func (c *MemoryCache) removeExpired(now time.Time) {
	for key, e := range c.entries {
		if !now.Before(e.expiresAt) {
			delete(c.entries, key)
		}
	}
}

// evictSoonestExpiring deletes the entry that would expire first, the one
// with the least life left. A linear scan is enough: it runs only when the
// cache is full of live entries. The caller holds c.mu.
func (c *MemoryCache) evictSoonestExpiring() {
	var (
		victim   string
		earliest time.Time
		found    bool
	)

	for key, e := range c.entries {
		if !found || e.expiresAt.Before(earliest) {
			victim, earliest, found = key, e.expiresAt, true
		}
	}

	if found {
		delete(c.entries, victim)
	}
}

// sweep removes expired entries every ttl until Close, so entries nobody
// reads again do not hold memory long past their TTL.
func (c *MemoryCache) sweep() {
	defer close(c.done)

	ticker := time.NewTicker(c.ttl)
	defer ticker.Stop()

	for {
		select {
		case <-c.stop:
			return
		case <-ticker.C:
			c.mu.Lock()
			c.removeExpired(c.now())
			c.mu.Unlock()
		}
	}
}

// photoKey is where the URL of the photo ref at width is cached.
func photoKey(ref string, width int) string {
	return photoKeyPrefix + strconv.Itoa(width) + ":" + ref
}
