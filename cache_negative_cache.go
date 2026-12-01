package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey    = errors.New("invalid cache key")
	ErrKeyLimit      = errors.New("cache key limit reached")
	ErrNegativeLimit = errors.New("negative cache limit reached")
	ErrBadSnapshot   = errors.New("malformed negative cache snapshot")
)

// Key states reported by the cache.
const (
	KeyStateUnknown   = "unknown"
	KeyStatePending   = "pending_confirmation"
	KeyStateNegative  = "negative"
	KeyStatePositive  = "positive"
	snapshotVersion   = 1
	requiredMissCount = 2
)

// NegativeCacheConfig carries the confirmation and capacity budgets.
type NegativeCacheConfig struct {
	Confirmations    int
	NegativeTTL      time.Duration
	MaxNegative      int
	MaxKeys          int
	ConfirmRetention time.Duration
}

// KeyRecord is the cached knowledge about one key.
type KeyRecord struct {
	Key           string
	State         string
	Value         string
	Confirmations int
	ErrorCount    int
	OriginErrors  int
	PendingSince  time.Time
	NegativeUntil time.Time
	UpdatedAt     time.Time
}

// ReadResult is what a caller sees for one read.
type ReadResult struct {
	Key             string
	State           string
	Hit             bool
	Value           string
	ConfirmedAbsent bool
	SourceRequired  bool
}

// NegativeCacheStats summarises the cache content.
type NegativeCacheStats struct {
	Keys            int
	PositiveEntries int
	PendingEntries  int
	NegativeEntries int
	OriginErrors    int
}

type negativeSnapshot struct {
	Version int         `json:"version"`
	Keys    []KeyRecord `json:"keys"`
}

// CacheNegativeCache protects an origin with a confirmation-gated negative cache.
type CacheNegativeCache struct {
	mu            sync.Mutex
	cfg           NegativeCacheConfig
	now           time.Time
	records       map[string]KeyRecord
	negativeCount int
}

// NewCacheNegativeCache builds an empty cache and fills unset budgets with defaults.
func NewCacheNegativeCache(cfg NegativeCacheConfig) *CacheNegativeCache {
	if cfg.Confirmations <= 0 {
		cfg.Confirmations = requiredMissCount
	}
	if cfg.NegativeTTL <= 0 {
		cfg.NegativeTTL = 30 * time.Second
	}
	if cfg.MaxNegative <= 0 {
		cfg.MaxNegative = 100000
	}
	if cfg.MaxKeys <= 0 {
		cfg.MaxKeys = 1000000
	}
	if cfg.ConfirmRetention <= 0 {
		cfg.ConfirmRetention = 10 * time.Minute
	}
	return &CacheNegativeCache{
		cfg:     cfg,
		records: make(map[string]KeyRecord),
	}
}

// Config returns the budgets the cache was built with.
func (c *CacheNegativeCache) Config() NegativeCacheConfig {
	return c.cfg
}

// SetNow moves the cache clock used for confirmation and expiry windows.
func (c *CacheNegativeCache) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// Read serves a key from the cache or asks the caller to go to the origin.
func (c *CacheNegativeCache) Read(key string) (ReadResult, error) {
	if strings.TrimSpace(key) == "" {
		return ReadResult{}, fmt.Errorf("%w: blank key", ErrInvalidKey)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTimeLocked()
	record, ok := c.records[key]
	if !ok {
		return ReadResult{
			Key:            key,
			State:          KeyStateUnknown,
			SourceRequired: true,
		}, nil
	}

	switch record.State {
	case KeyStatePositive:
		return ReadResult{
			Key:   key,
			State: KeyStatePositive,
			Hit:   true,
			Value: record.Value,
		}, nil
	case KeyStateNegative:
		if !record.NegativeUntil.After(now) {
			delete(c.records, key)
			c.negativeCount--
			return ReadResult{
				Key:            key,
				State:          KeyStateUnknown,
				SourceRequired: true,
			}, nil
		}
		return ReadResult{
			Key:             key,
			State:           KeyStateNegative,
			Hit:             true,
			ConfirmedAbsent: true,
		}, nil
	case KeyStatePending:
		return ReadResult{
			Key:            key,
			State:          KeyStatePending,
			SourceRequired: true,
		}, nil
	default:
		return ReadResult{
			Key:            key,
			State:          KeyStateUnknown,
			SourceRequired: true,
		}, nil
	}
}

// RecordOriginMiss records one origin answer that the key does not exist.
func (c *CacheNegativeCache) RecordOriginMiss(key string) (KeyRecord, error) {
	if strings.TrimSpace(key) == "" {
		return KeyRecord{}, fmt.Errorf("%w: blank key", ErrInvalidKey)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTimeLocked()
	record, exists := c.records[key]
	if !exists {
		if len(c.records) >= c.cfg.MaxKeys {
			return KeyRecord{}, fmt.Errorf("%w: %q", ErrKeyLimit, key)
		}
		record = KeyRecord{
			Key:           key,
			State:         KeyStatePending,
			Confirmations: 1,
			PendingSince:  now,
			UpdatedAt:     now,
		}
		c.records[key] = record
		return record, nil
	}

	if record.State == KeyStateNegative && !record.NegativeUntil.After(now) {
		c.negativeCount--
		record.State = KeyStatePending
		record.Confirmations = 1
		record.PendingSince = now
		record.NegativeUntil = time.Time{}
		record.Value = ""
		record.UpdatedAt = now
		c.records[key] = record
		return record, nil
	}

	switch record.State {
	case KeyStatePositive, KeyStateUnknown:
		record.State = KeyStatePending
		record.Confirmations = 1
		record.PendingSince = now
		record.NegativeUntil = time.Time{}
		record.Value = ""
		record.UpdatedAt = now
		c.records[key] = record
		return record, nil
	case KeyStatePending:
		if record.PendingSince.IsZero() || now.Sub(record.PendingSince) > c.cfg.ConfirmRetention {
			record.Confirmations = 1
			record.PendingSince = now
			record.NegativeUntil = time.Time{}
			record.UpdatedAt = now
			c.records[key] = record
			return record, nil
		}

		if record.Confirmations < requiredMissCount {
			record.Confirmations++
		}
		record.UpdatedAt = now

		if record.Confirmations >= requiredMissCount && c.negativeCount >= c.cfg.MaxNegative {
			c.records[key] = record
			return record, fmt.Errorf("%w: %q", ErrNegativeLimit, key)
		}

		if record.Confirmations >= requiredMissCount {
			record.State = KeyStateNegative
			record.NegativeUntil = now.Add(c.cfg.NegativeTTL)
			c.negativeCount++
		}

		c.records[key] = record
		return record, nil
	case KeyStateNegative:
		record.UpdatedAt = now
		c.records[key] = record
		return record, nil
	default:
		return record, nil
	}
}

// RecordOriginError records an origin failure without changing key knowledge.
func (c *CacheNegativeCache) RecordOriginError(key, reason string) (KeyRecord, error) {
	if strings.TrimSpace(key) == "" {
		return KeyRecord{}, fmt.Errorf("%w: blank key", ErrInvalidKey)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTimeLocked()
	record, exists := c.records[key]
	if !exists {
		if len(c.records) >= c.cfg.MaxKeys {
			return KeyRecord{}, fmt.Errorf("%w: %q", ErrKeyLimit, key)
		}
		record = KeyRecord{Key: key, State: KeyStateUnknown}
	}

	record.ErrorCount++
	record.OriginErrors++
	record.UpdatedAt = now
	c.records[key] = record
	return record, nil
}

// RecordOriginHit records a value returned by the origin.
func (c *CacheNegativeCache) RecordOriginHit(key, value string) (KeyRecord, error) {
	if strings.TrimSpace(key) == "" {
		return KeyRecord{}, fmt.Errorf("%w: blank key", ErrInvalidKey)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTimeLocked()
	record, exists := c.records[key]
	if !exists {
		if len(c.records) >= c.cfg.MaxKeys {
			return KeyRecord{}, fmt.Errorf("%w: %q", ErrKeyLimit, key)
		}
		record = KeyRecord{Key: key}
	}

	if record.State == KeyStateNegative {
		c.negativeCount--
	}

	record.State = KeyStatePositive
	record.Value = value
	record.Confirmations = 0
	record.PendingSince = time.Time{}
	record.NegativeUntil = time.Time{}
	record.UpdatedAt = now
	c.records[key] = record
	return record, nil
}

// WriteKey stores a fresh value and clears any negative knowledge.
func (c *CacheNegativeCache) WriteKey(key, value string) (KeyRecord, error) {
	if strings.TrimSpace(key) == "" {
		return KeyRecord{}, fmt.Errorf("%w: blank key", ErrInvalidKey)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTimeLocked()
	record, exists := c.records[key]
	if !exists {
		if len(c.records) >= c.cfg.MaxKeys {
			return KeyRecord{}, fmt.Errorf("%w: %q", ErrKeyLimit, key)
		}
		record = KeyRecord{Key: key}
	}

	if record.State == KeyStateNegative {
		c.negativeCount--
	}

	record.State = KeyStatePositive
	record.Value = value
	record.Confirmations = 0
	record.PendingSince = time.Time{}
	record.NegativeUntil = time.Time{}
	record.UpdatedAt = now
	c.records[key] = record
	return record, nil
}

// KeyStatus returns the cached record of one key.
func (c *CacheNegativeCache) KeyStatus(key string) (KeyRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.records[key]
	return record, ok
}

// ConfirmCount returns how many consecutive origin misses were counted.
func (c *CacheNegativeCache) ConfirmCount(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.records[key]
	if !ok {
		return 0
	}
	return record.Confirmations
}

// PurgePrefix removes negative entries whose key starts with the prefix.
func (c *CacheNegativeCache) PurgePrefix(prefix string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	removed := 0
	for key, record := range c.records {
		if record.State == KeyStateNegative && strings.HasPrefix(key, prefix) {
			delete(c.records, key)
			c.negativeCount--
			removed++
		}
	}
	return removed, nil
}

// ExpireNegative sweeps negative entries whose deadline has passed.
func (c *CacheNegativeCache) ExpireNegative(now time.Time) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	removed := 0
	for key, record := range c.records {
		if record.State == KeyStateNegative && !record.NegativeUntil.After(now) {
			delete(c.records, key)
			c.negativeCount--
			removed++
		}
	}
	return removed, nil
}

// Stats returns the current entry counts.
func (c *CacheNegativeCache) Stats() NegativeCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := NegativeCacheStats{Keys: len(c.records)}
	for _, record := range c.records {
		switch record.State {
		case KeyStatePositive:
			stats.PositiveEntries++
		case KeyStatePending:
			stats.PendingEntries++
		case KeyStateNegative:
			stats.NegativeEntries++
		}
		stats.OriginErrors += record.ErrorCount
	}
	return stats
}

// Snapshot serialises the cache for recovery.
func (c *CacheNegativeCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := make([]KeyRecord, 0, len(c.records))
	for _, record := range c.records {
		keys = append(keys, record)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].Key < keys[j].Key
	})

	data, err := json.Marshal(negativeSnapshot{Version: snapshotVersion, Keys: keys})
	if err != nil {
		return nil, fmt.Errorf("marshal negative cache snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the cache content with a snapshot payload.
func (c *CacheNegativeCache) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var snapshot negativeSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotVersion || snapshot.Keys == nil {
		return fmt.Errorf("%w: unsupported snapshot format", ErrBadSnapshot)
	}

	candidate := make(map[string]KeyRecord, len(snapshot.Keys))
	for _, record := range snapshot.Keys {
		if strings.TrimSpace(record.Key) == "" {
			return fmt.Errorf("%w: blank snapshot key", ErrBadSnapshot)
		}
		if _, duplicate := candidate[record.Key]; duplicate {
			return fmt.Errorf("%w: duplicate key %q", ErrBadSnapshot, record.Key)
		}
		if record.Confirmations < 0 || record.ErrorCount < 0 || record.OriginErrors < 0 {
			return fmt.Errorf("%w: negative counter for %q", ErrBadSnapshot, record.Key)
		}

		switch record.State {
		case KeyStateUnknown:
			if record.Confirmations != 0 {
				return fmt.Errorf("%w: unknown key %q with confirmations", ErrBadSnapshot, record.Key)
			}
		case KeyStatePending:
			if record.Confirmations < 1 || record.Confirmations > requiredMissCount {
				return fmt.Errorf("%w: invalid pending count for %q", ErrBadSnapshot, record.Key)
			}
		case KeyStateNegative:
			if record.Confirmations != requiredMissCount || record.NegativeUntil.IsZero() {
				return fmt.Errorf("%w: invalid negative record %q", ErrBadSnapshot, record.Key)
			}
		case KeyStatePositive:
			if record.Confirmations != 0 {
				return fmt.Errorf("%w: positive record %q with confirmations", ErrBadSnapshot, record.Key)
			}
		default:
			return fmt.Errorf("%w: unknown state %q for %q", ErrBadSnapshot, record.State, record.Key)
		}

		candidate[record.Key] = record
	}

	c.records = candidate
	c.negativeCount = 0
	for _, record := range candidate {
		if record.State == KeyStateNegative {
			c.negativeCount++
		}
	}
	return nil
}

func (c *CacheNegativeCache) currentTimeLocked() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}
