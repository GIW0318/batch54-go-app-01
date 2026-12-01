package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidChange   = errors.New("invalid change id")
	ErrInvalidVersion  = errors.New("invalid version")
	ErrInvalidKeys     = errors.New("invalid readable keys")
	ErrInvalidCount    = errors.New("invalid instance count")
	ErrNoWindow        = errors.New("compat window not opened")
	ErrWindowState     = errors.New("compat window state conflict")
	ErrWindowClosed    = errors.New("compat window is closed")
	ErrVersionExists   = errors.New("version already registered")
	ErrVersionLimit    = errors.New("active version limit reached")
	ErrVersionNotFound = errors.New("version not found")
	ErrLegacyInstances = errors.New("legacy instances still alive")
	ErrCooldownActive  = errors.New("legacy cooldown still active")
	ErrNoNewVersion    = errors.New("no new version registered")
	ErrBadSnapshot     = errors.New("malformed compat window snapshot")
)

// Compat window states.
const (
	WindowStateNotOpen     = "not_open"
	WindowStateOpen        = "open"
	WindowStateTightenable = "tightenable"
	WindowStateClosed      = "closed"
)

const (
	defaultMaxActiveVersions = 4
	defaultMaxWindowDuration = 48 * time.Hour
	defaultCooldown          = 5 * time.Minute
)

// CompatConfig carries the version and window budgets.
type CompatConfig struct {
	MaxActiveVersions int
	MaxWindowDuration time.Duration
	Cooldown          time.Duration
}

// VersionRecord is one participating service version and its readable keys.
type VersionRecord struct {
	Version      string
	ReadableKeys []string
	Legacy       bool
	Instances    int
	RegisteredAt time.Time
}

// CompatWindow is the state of one configuration compatibility window.
type CompatWindow struct {
	ChangeID      string
	State         string
	Versions      []VersionRecord
	LegacyLive    int
	CooldownSince time.Time
	OpenedAt      time.Time
	ClosedAt      time.Time
	RemovableKeys []string
	RetainedKeys  []string
	Expired       bool
}

// TightenResult reports which keys may be deleted and which must stay.
type TightenResult struct {
	RemovableKeys []string
	RetainedKeys  []string
	State         string
}

// ConfigCompatWindow gates key deletion on legacy instance drain and cooldown.
type ConfigCompatWindow struct {
	cfg CompatConfig

	mu     sync.Mutex
	now    time.Time
	window CompatWindow
}

// NewConfigCompatWindow builds an unopened window with the given budgets.
func NewConfigCompatWindow(cfg CompatConfig) *ConfigCompatWindow {
	if cfg.MaxActiveVersions <= 0 {
		cfg.MaxActiveVersions = defaultMaxActiveVersions
	}
	if cfg.MaxActiveVersions > defaultMaxActiveVersions {
		cfg.MaxActiveVersions = defaultMaxActiveVersions
	}
	if cfg.MaxWindowDuration <= 0 {
		cfg.MaxWindowDuration = defaultMaxWindowDuration
	}
	if cfg.MaxWindowDuration > defaultMaxWindowDuration {
		cfg.MaxWindowDuration = defaultMaxWindowDuration
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = defaultCooldown
	}

	return &ConfigCompatWindow{
		cfg: cfg,
		now: time.Now(),
		window: CompatWindow{
			State: WindowStateNotOpen,
		},
	}
}

// Config returns the effective window budgets.
func (c *ConfigCompatWindow) Config() CompatConfig {
	return c.cfg
}

// SetNow moves the window clock used for cooldown and expiry checks.
func (c *ConfigCompatWindow) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// OpenWindow opens a compatibility window for one configuration change.
func (c *ConfigCompatWindow) OpenWindow(changeID string) (CompatWindow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.window.State == WindowStateClosed {
		return CompatWindow{}, ErrWindowClosed
	}
	if c.window.State == WindowStateOpen || c.window.State == WindowStateTightenable {
		return CompatWindow{}, ErrWindowState
	}

	changeID = strings.TrimSpace(changeID)
	if changeID == "" {
		return CompatWindow{}, ErrInvalidChange
	}

	c.window = CompatWindow{
		ChangeID: changeID,
		State:    WindowStateOpen,
		Versions: make([]VersionRecord, 0),
		OpenedAt: c.now,
	}
	return c.windowCopyLocked(), nil
}

// RegisterVersion joins a service version and its readable key set to the window.
func (c *ConfigCompatWindow) RegisterVersion(version string, readableKeys []string, legacy bool) (VersionRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.requireUsableWindowLocked(); err != nil {
		return VersionRecord{}, err
	}

	version = strings.TrimSpace(version)
	if version == "" {
		return VersionRecord{}, ErrInvalidVersion
	}
	if c.versionIndexLocked(version) >= 0 {
		return VersionRecord{}, ErrVersionExists
	}
	if len(c.window.Versions) >= c.cfg.MaxActiveVersions {
		return VersionRecord{}, ErrVersionLimit
	}

	keys, err := normalizeKeys(readableKeys)
	if err != nil {
		return VersionRecord{}, err
	}

	record := VersionRecord{
		Version:      version,
		ReadableKeys: keys,
		Legacy:       legacy,
		Instances:    0,
		RegisteredAt: c.now,
	}
	c.window.Versions = append(c.window.Versions, record)
	if legacy && c.window.LegacyLive == 0 {
		c.window.CooldownSince = c.now
	}

	if c.window.State == WindowStateTightenable {
		c.window.State = WindowStateOpen
		c.window.RemovableKeys = nil
		c.window.RetainedKeys = nil
	}

	return cloneVersionRecord(record), nil
}

// ReportInstances records the live instance count of one version.
func (c *ConfigCompatWindow) ReportInstances(version string, count int) (VersionRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.requireUsableWindowLocked(); err != nil {
		return VersionRecord{}, err
	}
	if count < 0 {
		return VersionRecord{}, ErrInvalidCount
	}

	index := c.versionIndexLocked(strings.TrimSpace(version))
	if index < 0 {
		return VersionRecord{}, ErrVersionNotFound
	}

	previousLegacyLive := c.window.LegacyLive
	record := &c.window.Versions[index]
	record.Instances = count
	c.window.LegacyLive = c.legacyLiveLocked()

	if c.window.State == WindowStateTightenable && record.Legacy && count > 0 {
		c.window.State = WindowStateOpen
		c.window.RemovableKeys = nil
		c.window.RetainedKeys = nil
		c.window.CooldownSince = time.Time{}
	}

	if record.Legacy {
		switch {
		case c.window.LegacyLive > 0:
			c.window.CooldownSince = time.Time{}
		case c.window.LegacyLive == 0 && (previousLegacyLive > 0 || c.window.CooldownSince.IsZero()):
			c.window.CooldownSince = c.now
		}
	}

	return cloneVersionRecord(*record), nil
}

// CanTighten reports whether applying a tighten would succeed now.
func (c *ConfigCompatWindow) CanTighten() (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return false, ErrNoWindow
	}
	if c.window.State == WindowStateClosed {
		return false, nil
	}
	if c.expiredLocked() {
		return false, nil
	}
	if c.window.State == WindowStateTightenable {
		return true, nil
	}
	if c.window.State != WindowStateOpen {
		return false, ErrWindowState
	}
	if c.window.LegacyLive > 0 || len(c.newVersionsLocked()) == 0 {
		return false, nil
	}
	if len(c.legacyVersionsLocked()) == 0 {
		return true, nil
	}
	if c.window.CooldownSince.IsZero() || c.now.Before(c.window.CooldownSince.Add(c.cfg.Cooldown)) {
		return false, nil
	}
	return true, nil
}

// ApplyTighten freezes the removable key set once legacy instances drained.
func (c *ConfigCompatWindow) ApplyTighten() (TightenResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return TightenResult{}, ErrNoWindow
	}
	if c.window.State == WindowStateClosed {
		return TightenResult{}, ErrWindowClosed
	}
	if c.expiredLocked() {
		return TightenResult{}, ErrWindowState
	}
	if c.window.State == WindowStateTightenable {
		return TightenResult{
			RemovableKeys: cloneStrings(c.window.RemovableKeys),
			RetainedKeys:  cloneStrings(c.window.RetainedKeys),
			State:         WindowStateTightenable,
		}, nil
	}
	if c.window.State != WindowStateOpen {
		return TightenResult{}, ErrWindowState
	}
	if c.window.LegacyLive > 0 {
		return TightenResult{}, ErrLegacyInstances
	}
	if len(c.newVersionsLocked()) == 0 {
		return TightenResult{}, ErrNoNewVersion
	}
	if len(c.legacyVersionsLocked()) > 0 {
		if c.window.CooldownSince.IsZero() || c.now.Before(c.window.CooldownSince.Add(c.cfg.Cooldown)) {
			return TightenResult{}, ErrCooldownActive
		}
	}

	removable, retained := c.tightenKeysLocked()
	c.window.State = WindowStateTightenable
	c.window.RemovableKeys = cloneStrings(removable)
	c.window.RetainedKeys = cloneStrings(retained)

	return TightenResult{
		RemovableKeys: cloneStrings(removable),
		RetainedKeys:  cloneStrings(retained),
		State:         WindowStateTightenable,
	}, nil
}

// CloseWindow closes a tightened window for good.
func (c *ConfigCompatWindow) CloseWindow() (CompatWindow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return CompatWindow{}, ErrNoWindow
	}
	if c.window.State == WindowStateClosed {
		return CompatWindow{}, ErrWindowClosed
	}
	if c.window.State != WindowStateTightenable {
		return CompatWindow{}, ErrWindowState
	}

	c.window.State = WindowStateClosed
	c.window.ClosedAt = c.now
	return c.windowCopyLocked(), nil
}

// Status returns a copy of the current window record.
func (c *ConfigCompatWindow) Status() (CompatWindow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return CompatWindow{}, ErrNoWindow
	}
	return c.windowCopyLocked(), nil
}

// Keys returns the intersection of readable keys across all new versions.
func (c *ConfigCompatWindow) Keys() ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return nil, ErrNoWindow
	}
	return c.newKeyIntersectionLocked(), nil
}

// CheckRead reports whether a version declares one key readable.
func (c *ConfigCompatWindow) CheckRead(version, key string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return false, ErrNoWindow
	}

	index := c.versionIndexLocked(strings.TrimSpace(version))
	if index < 0 {
		return false, ErrVersionNotFound
	}
	record := c.window.Versions[index]
	if c.window.State == WindowStateClosed && record.Legacy {
		return false, ErrWindowClosed
	}

	key = strings.TrimSpace(key)
	if key == "" {
		return false, nil
	}
	for _, readable := range record.ReadableKeys {
		if readable == key {
			return true, nil
		}
	}
	return false, nil
}

// Snapshot serialises the window, versions and cooldown start.
func (c *ConfigCompatWindow) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasWindowLocked() {
		return nil, ErrNoWindow
	}

	window := c.windowCopyLocked()
	data, err := json.Marshal(window)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the window content with a snapshot payload.
func (c *ConfigCompatWindow) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var window CompatWindow
	if err := json.Unmarshal(data, &window); err != nil {
		return ErrBadSnapshot
	}
	if err := c.validateSnapshotLocked(window); err != nil {
		return err
	}

	window.Expired = false
	c.window = cloneWindow(window)
	return nil
}

func (c *ConfigCompatWindow) requireUsableWindowLocked() error {
	if !c.hasWindowLocked() {
		return ErrNoWindow
	}
	if c.window.State == WindowStateClosed {
		return ErrWindowClosed
	}
	if c.expiredLocked() {
		return ErrWindowState
	}
	return nil
}

func (c *ConfigCompatWindow) hasWindowLocked() bool {
	return c.window.State != "" && c.window.State != WindowStateNotOpen
}

func (c *ConfigCompatWindow) expiredLocked() bool {
	if !c.hasWindowLocked() || c.window.State == WindowStateClosed || c.window.OpenedAt.IsZero() {
		return false
	}
	return !c.now.Before(c.window.OpenedAt.Add(c.cfg.MaxWindowDuration))
}

func (c *ConfigCompatWindow) versionIndexLocked(version string) int {
	for i := range c.window.Versions {
		if c.window.Versions[i].Version == version {
			return i
		}
	}
	return -1
}

func (c *ConfigCompatWindow) legacyLiveLocked() int {
	total := 0
	for i := range c.window.Versions {
		if c.window.Versions[i].Legacy {
			total += c.window.Versions[i].Instances
		}
	}
	return total
}

func (c *ConfigCompatWindow) legacyVersionsLocked() []VersionRecord {
	records := make([]VersionRecord, 0)
	for i := range c.window.Versions {
		if c.window.Versions[i].Legacy {
			records = append(records, cloneVersionRecord(c.window.Versions[i]))
		}
	}
	return records
}

func (c *ConfigCompatWindow) newVersionsLocked() []VersionRecord {
	records := make([]VersionRecord, 0)
	for i := range c.window.Versions {
		if !c.window.Versions[i].Legacy {
			records = append(records, cloneVersionRecord(c.window.Versions[i]))
		}
	}
	return records
}

func (c *ConfigCompatWindow) newKeyIntersectionLocked() []string {
	newVersions := c.newVersionsLocked()
	if len(newVersions) == 0 {
		return make([]string, 0)
	}

	intersection := make(map[string]struct{}, len(newVersions[0].ReadableKeys))
	for _, key := range newVersions[0].ReadableKeys {
		intersection[key] = struct{}{}
	}
	for i := 1; i < len(newVersions); i++ {
		next := make(map[string]struct{}, len(newVersions[i].ReadableKeys))
		for _, key := range newVersions[i].ReadableKeys {
			if _, ok := intersection[key]; ok {
				next[key] = struct{}{}
			}
		}
		intersection = next
	}
	return sortedSet(intersection)
}

func (c *ConfigCompatWindow) tightenKeysLocked() ([]string, []string) {
	legacyUnion := make(map[string]struct{})
	for i := range c.window.Versions {
		record := &c.window.Versions[i]
		if !record.Legacy {
			continue
		}
		for _, key := range record.ReadableKeys {
			legacyUnion[key] = struct{}{}
		}
	}

	retained := c.newKeyIntersectionLocked()
	retainedSet := make(map[string]struct{}, len(retained))
	for _, key := range retained {
		retainedSet[key] = struct{}{}
	}

	removableSet := make(map[string]struct{}, len(legacyUnion))
	for key := range legacyUnion {
		if _, keep := retainedSet[key]; !keep {
			removableSet[key] = struct{}{}
		}
	}
	return sortedSet(removableSet), cloneStrings(retained)
}

func (c *ConfigCompatWindow) windowCopyLocked() CompatWindow {
	window := cloneWindow(c.window)
	window.Expired = c.expiredLocked()
	return window
}

func (c *ConfigCompatWindow) validateSnapshotLocked(window CompatWindow) error {
	switch window.State {
	case WindowStateOpen, WindowStateTightenable, WindowStateClosed:
	default:
		return ErrBadSnapshot
	}
	if strings.TrimSpace(window.ChangeID) == "" || window.ChangeID != strings.TrimSpace(window.ChangeID) {
		return ErrBadSnapshot
	}
	if len(window.Versions) > c.cfg.MaxActiveVersions {
		return ErrBadSnapshot
	}
	if window.LegacyLive < 0 {
		return ErrBadSnapshot
	}

	versions := make(map[string]struct{}, len(window.Versions))
	legacyLive := 0
	for i := range window.Versions {
		record := window.Versions[i]
		if strings.TrimSpace(record.Version) == "" || record.Version != strings.TrimSpace(record.Version) {
			return ErrBadSnapshot
		}
		if _, exists := versions[record.Version]; exists {
			return ErrBadSnapshot
		}
		versions[record.Version] = struct{}{}
		if record.Instances < 0 || !validSortedKeys(record.ReadableKeys) {
			return ErrBadSnapshot
		}
		if record.Legacy {
			legacyLive += record.Instances
		}
	}
	if window.LegacyLive != legacyLive {
		return ErrBadSnapshot
	}
	if window.State == WindowStateTightenable && legacyLive != 0 {
		return ErrBadSnapshot
	}
	if window.State == WindowStateClosed && legacyLive != 0 {
		return ErrBadSnapshot
	}
	if !validSortedKeys(window.RemovableKeys) || !validSortedKeys(window.RetainedKeys) {
		return ErrBadSnapshot
	}
	if window.State == WindowStateOpen && (len(window.RemovableKeys) > 0 || len(window.RetainedKeys) > 0) {
		return ErrBadSnapshot
	}
	if window.State == WindowStateClosed && window.ClosedAt.IsZero() {
		return ErrBadSnapshot
	}
	return nil
}

func normalizeKeys(keys []string) ([]string, error) {
	set := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, ErrInvalidKeys
		}
		set[key] = struct{}{}
	}
	return sortedSet(set), nil
}

func sortedSet(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func validSortedKeys(keys []string) bool {
	for i := range keys {
		if strings.TrimSpace(keys[i]) == "" || keys[i] != strings.TrimSpace(keys[i]) {
			return false
		}
		if i > 0 && keys[i-1] >= keys[i] {
			return false
		}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func cloneVersionRecord(record VersionRecord) VersionRecord {
	record.ReadableKeys = cloneStrings(record.ReadableKeys)
	return record
}

func cloneWindow(window CompatWindow) CompatWindow {
	out := window
	out.Versions = make([]VersionRecord, len(window.Versions))
	for i := range window.Versions {
		out.Versions[i] = cloneVersionRecord(window.Versions[i])
	}
	out.RemovableKeys = cloneStrings(window.RemovableKeys)
	out.RetainedKeys = cloneStrings(window.RetainedKeys)
	return out
}
