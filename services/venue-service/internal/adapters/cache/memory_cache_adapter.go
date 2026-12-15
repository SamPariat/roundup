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
// with a search key. Bump the version when the cached shape changes.
const detailKeyPrefix = "venue:detail:v1:"

// photoKeyPrefix namespaces photo URL entries; the key holds the width and
// the photo reference, venue:photo:v1:{width}:{reference}.
const photoKeyPrefix = "venue:photo:v1:"

// entry is a cached value and when it stops being served.
type entry struct {
	value     []byte
	expiresAt time.Time
}

// MemoryCacheAdapter implements domain.VenueCache in process memory, storing
// domain types as JSON so every Get decodes a fresh copy: a caller that
// changes its result can never change the cache. Cache misses, absent or
// expired, are returned as (nil, nil), not as errors. Every failure is logged
// at warn level before it is returned. The cache holds at most maxEntries
// entries and is per instance, so it starts empty on every cold start.
type MemoryCacheAdapter struct {
	ttl        time.Duration
	maxEntries int
	log        *zap.Logger
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]entry
}

// NewMemoryCacheAdapter constructs a MemoryCacheAdapter holding at most
// maxEntries entries. The TTL is applied uniformly to all cache writes.
func NewMemoryCacheAdapter(ttl time.Duration, maxEntries int, log *zap.Logger) *MemoryCacheAdapter {
	return &MemoryCacheAdapter{
		ttl:        ttl,
		maxEntries: maxEntries,
		log:        log,
		now:        time.Now,
		entries:    make(map[string]entry),
	}
}

// GetNearby returns the cached search page for the given key.
// Returns nil, nil on a cache miss — the caller should fall through to the provider.
func (m *MemoryCacheAdapter) GetNearby(_ context.Context, key string) (*domain.SearchResult, error) {
	val, ok := m.get(key)
	if !ok {
		return nil, nil
	}

	var result domain.SearchResult
	if err := json.Unmarshal(val, &result); err != nil {
		m.log.Warn("failed to unmarshal nearby venues", zap.String("key", key), zap.Error(err))

		return nil, err
	}

	return &result, nil
}

// SetNearby serialises a search page to JSON and stores it under the key with the configured TTL.
func (m *MemoryCacheAdapter) SetNearby(_ context.Context, key string, result *domain.SearchResult) error {
	val, err := json.Marshal(result)
	if err != nil {
		m.log.Warn("failed to marshal nearby venues", zap.String("key", key), zap.Error(err))

		return err
	}

	m.set(key, val)

	return nil
}

// GetDetail returns the cached VenueDetail for the given placeID.
// Returns nil, nil on a cache miss.
func (m *MemoryCacheAdapter) GetDetail(_ context.Context, placeID string) (*domain.VenueDetail, error) {
	val, ok := m.get(detailKeyPrefix + placeID)
	if !ok {
		return nil, nil
	}

	var detail domain.VenueDetail
	if err := json.Unmarshal(val, &detail); err != nil {
		m.log.Warn("failed to unmarshal venue detail", zap.String("placeID", placeID), zap.Error(err))

		return nil, err
	}

	return &detail, nil
}

// SetDetail serialises detail to JSON and stores it under placeID with the configured TTL.
func (m *MemoryCacheAdapter) SetDetail(_ context.Context, placeID string, detail *domain.VenueDetail) error {
	val, err := json.Marshal(detail)
	if err != nil {
		m.log.Warn("failed to marshal venue detail", zap.String("placeID", placeID), zap.Error(err))

		return err
	}

	m.set(detailKeyPrefix+placeID, val)

	return nil
}

// GetPhotoURLs returns the cached URLs of refs at width. A miss is left out
// of the map.
func (m *MemoryCacheAdapter) GetPhotoURLs(_ context.Context, refs []string, width int) (map[string]string, error) {
	urls := make(map[string]string, len(refs))

	for _, ref := range refs {
		if val, ok := m.get(photoKey(ref, width)); ok {
			urls[ref] = string(val)
		}
	}

	return urls, nil
}

// SetPhotoURLs stores each URL under its reference and width, with the
// configured TTL. A URL is a string, so it is stored as is, not as JSON.
func (m *MemoryCacheAdapter) SetPhotoURLs(_ context.Context, urls map[string]string, width int) error {
	for ref, url := range urls {
		m.set(photoKey(ref, width), []byte(url))
	}

	return nil
}

// get returns the value stored under key, deleting it if it has expired.
// Stored values are replaced, never written to, so the caller may read the
// bytes after the lock is released.
func (m *MemoryCacheAdapter) get(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.entries[key]
	if !ok {
		return nil, false
	}

	if !m.now().Before(e.expiresAt) {
		delete(m.entries, key)

		return nil, false
	}

	return e.value, true
}

// set stores val under key with the configured TTL. A new key in a full cache
// first clears the expired entries and, if none had expired, evicts the entry
// that expires soonest; overwriting a key never evicts another.
func (m *MemoryCacheAdapter) set(key string, val []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()

	if _, exists := m.entries[key]; !exists && len(m.entries) >= m.maxEntries {
		m.removeExpired(now)

		if len(m.entries) >= m.maxEntries {
			m.evictSoonestExpiring()
		}
	}

	m.entries[key] = entry{value: val, expiresAt: now.Add(m.ttl)}
}

// removeExpired deletes every entry that has expired by now. The caller
// holds m.mu.
func (m *MemoryCacheAdapter) removeExpired(now time.Time) {
	for key, e := range m.entries {
		if !now.Before(e.expiresAt) {
			delete(m.entries, key)
		}
	}
}

// evictSoonestExpiring deletes the entry that expires first. A linear scan is
// enough: it only runs when the cache is full of live entries. The caller
// holds m.mu.
func (m *MemoryCacheAdapter) evictSoonestExpiring() {
	var (
		oldest   string
		earliest time.Time
	)

	for key, e := range m.entries {
		if earliest.IsZero() || e.expiresAt.Before(earliest) {
			oldest, earliest = key, e.expiresAt
		}
	}

	delete(m.entries, oldest)
}

// photoKey is where the URL of the photo ref at width is cached.
func photoKey(ref string, width int) string {
	return photoKeyPrefix + strconv.Itoa(width) + ":" + ref
}
