package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
}

// NewConfigCompatWindow builds an unopened window with the given budgets.
func NewConfigCompatWindow(cfg CompatConfig) *ConfigCompatWindow {
	return &ConfigCompatWindow{cfg: cfg}
}

// Config returns the effective window budgets.
func (c *ConfigCompatWindow) Config() CompatConfig {
	return c.cfg
}

// SetNow moves the window clock used for cooldown and expiry checks.
func (c *ConfigCompatWindow) SetNow(now time.Time) {
}

// OpenWindow opens a compatibility window for one configuration change.
func (c *ConfigCompatWindow) OpenWindow(changeID string) (CompatWindow, error) {
	return CompatWindow{}, errNotImplemented
}

// RegisterVersion joins a service version and its readable key set to the window.
func (c *ConfigCompatWindow) RegisterVersion(version string, readableKeys []string, legacy bool) (VersionRecord, error) {
	return VersionRecord{}, errNotImplemented
}

// ReportInstances records the live instance count of one version.
func (c *ConfigCompatWindow) ReportInstances(version string, count int) (VersionRecord, error) {
	return VersionRecord{}, errNotImplemented
}

// CanTighten reports whether applying a tighten would succeed now.
func (c *ConfigCompatWindow) CanTighten() (bool, error) {
	return false, errNotImplemented
}

// ApplyTighten freezes the removable key set once legacy instances drained.
func (c *ConfigCompatWindow) ApplyTighten() (TightenResult, error) {
	return TightenResult{}, errNotImplemented
}

// CloseWindow closes a tightened window for good.
func (c *ConfigCompatWindow) CloseWindow() (CompatWindow, error) {
	return CompatWindow{}, errNotImplemented
}

// Status returns a copy of the current window record.
func (c *ConfigCompatWindow) Status() (CompatWindow, error) {
	return CompatWindow{}, errNotImplemented
}

// Keys returns the intersection of readable keys across all new versions.
func (c *ConfigCompatWindow) Keys() ([]string, error) {
	return nil, errNotImplemented
}

// CheckRead reports whether a version declares one key readable.
func (c *ConfigCompatWindow) CheckRead(version, key string) (bool, error) {
	return false, errNotImplemented
}

// Snapshot serialises the window, versions and cooldown start.
func (c *ConfigCompatWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the window content with a snapshot payload.
func (c *ConfigCompatWindow) Restore(data []byte) error {
	return errNotImplemented
}
