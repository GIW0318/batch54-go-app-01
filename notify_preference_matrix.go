package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPreference = errors.New("invalid notification preference")
	ErrLocked            = errors.New("preference category is organization locked")
	ErrCategoryLimit     = errors.New("category limit reached for user")
	ErrChannelLimit      = errors.New("channel limit reached")
)

// Resolution sources, ordered from strongest to weakest.
const (
	SourceOrg      = "org"
	SourceUser     = "user"
	SourceCategory = "category"
	SourceChannel  = "channel"
)

// PreferenceConfig carries the per-user and global limits.
type PreferenceConfig struct {
	MaxCategoriesPerUser int
	MaxChannels          int
}

// Resolution is the effective value of one user-category-channel cell.
type Resolution struct {
	UserID   string
	Category string
	Channel  string
	Enabled  bool
	Source   string
	Locked   bool
}

// Layer is one source considered while resolving a cell.
type Layer struct {
	Level    string
	Value    bool
	Present  bool
	Selected bool
}

// Explanation is the ordered four-layer account of one resolution.
type Explanation struct {
	UserID   string
	Category string
	Channel  string
	Enabled  bool
	Source   string
	Locked   bool
	Layers   []Layer
}

// MatrixCell is one resolved cell of a user matrix.
type MatrixCell struct {
	Category string
	Channel  string
	Enabled  bool
	Source   string
	Locked   bool
}

type preferenceKey struct {
	user     string
	category string
	channel  string
}

type channelPolicyKey struct {
	category string
	channel  string
}

// NotifyPreferenceMatrix owns org policies, user overrides and defaults.
type NotifyPreferenceMatrix struct {
	mu sync.Mutex

	cfg              PreferenceConfig
	orgPolicies      map[channelPolicyKey]bool
	categoryDefaults map[string]bool
	channelDefaults  map[string]bool
	categories       map[string]bool
	channels         map[string]bool
	userCells        map[preferenceKey]bool
	userCategories   map[string]map[string]bool
	lockedCategories map[string]map[string]bool
}

// NewNotifyPreferenceMatrix builds an empty matrix with the given limits.
func NewNotifyPreferenceMatrix(cfg PreferenceConfig) *NotifyPreferenceMatrix {
	if cfg.MaxCategoriesPerUser <= 0 {
		cfg.MaxCategoriesPerUser = 50
	}
	if cfg.MaxChannels <= 0 {
		cfg.MaxChannels = 10
	}
	return &NotifyPreferenceMatrix{
		cfg:              cfg,
		orgPolicies:      make(map[channelPolicyKey]bool),
		categoryDefaults: make(map[string]bool),
		channelDefaults:  make(map[string]bool),
		categories:       make(map[string]bool),
		channels:         make(map[string]bool),
		userCells:        make(map[preferenceKey]bool),
		userCategories:   make(map[string]map[string]bool),
		lockedCategories: make(map[string]map[string]bool),
	}
}

// Config returns the limits the matrix was built with.
func (m *NotifyPreferenceMatrix) Config() PreferenceConfig {
	return m.cfg
}

// SetUserPreference writes one user override unless the category is locked.
func (m *NotifyPreferenceMatrix) SetUserPreference(userID, category, channel string, enabled bool) error {
	return errNotImplemented
}

// SetOrgPolicy writes the organization-mandated value of one category-channel.
func (m *NotifyPreferenceMatrix) SetOrgPolicy(category, channel string, enabled bool) error {
	return errNotImplemented
}

// SetCategoryDefault writes the category-level inherited value.
func (m *NotifyPreferenceMatrix) SetCategoryDefault(category string, enabled bool) error {
	return errNotImplemented
}

// SetChannelDefault writes the channel-level inherited value.
func (m *NotifyPreferenceMatrix) SetChannelDefault(channel string, enabled bool) error {
	return errNotImplemented
}

// Resolve returns the effective value and its winning source.
func (m *NotifyPreferenceMatrix) Resolve(userID, category, channel string) (Resolution, error) {
	return Resolution{}, errNotImplemented
}

// LockCategory prevents further user writes for one user and category.
func (m *NotifyPreferenceMatrix) LockCategory(userID, category string) error {
	return errNotImplemented
}

// UnlockCategory lifts the organization lock of one user and category.
func (m *NotifyPreferenceMatrix) UnlockCategory(userID, category string) error {
	return errNotImplemented
}

// Locked reports whether one user and category is organization locked.
func (m *NotifyPreferenceMatrix) Locked(userID, category string) bool {
	return false
}

// Explain returns the four source layers behind one resolution.
func (m *NotifyPreferenceMatrix) Explain(userID, category, channel string) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// GetMatrix returns every registered cell of one user ordered by category and channel.
func (m *NotifyPreferenceMatrix) GetMatrix(userID string) ([]MatrixCell, error) {
	return nil, errNotImplemented
}
