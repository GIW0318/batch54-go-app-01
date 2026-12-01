package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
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
	if invalidUserCategoryChannel(userID, category, channel) {
		return ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.lockedLocked(userID, category) {
		return ErrLocked
	}

	categoryRegistered := m.categoryRegisteredLocked(userID, category)
	channelRegistered := m.channels[channel]

	if !categoryRegistered && m.categoryCountLocked(userID) >= m.cfg.MaxCategoriesPerUser {
		return ErrCategoryLimit
	}
	if !channelRegistered && len(m.channels) >= m.cfg.MaxChannels {
		return ErrChannelLimit
	}

	if !categoryRegistered {
		m.registerCategoryLocked(userID, category)
	}
	if !channelRegistered {
		m.channels[channel] = true
	}
	m.userCells[preferenceKey{user: userID, category: category, channel: channel}] = enabled
	return nil
}

// SetOrgPolicy writes the organization-mandated value of one category-channel.
func (m *NotifyPreferenceMatrix) SetOrgPolicy(category, channel string, enabled bool) error {
	if invalidCategoryChannel(category, channel) {
		return ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	channelRegistered := m.channels[channel]
	if !channelRegistered && len(m.channels) >= m.cfg.MaxChannels {
		return ErrChannelLimit
	}

	m.orgPolicies[channelPolicyKey{category: category, channel: channel}] = enabled
	if !channelRegistered {
		m.channels[channel] = true
	}
	return nil
}

// SetCategoryDefault writes the category-level inherited value.
func (m *NotifyPreferenceMatrix) SetCategoryDefault(category string, enabled bool) error {
	if blank(category) {
		return ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.categoryDefaults[category] = enabled
	return nil
}

// SetChannelDefault writes the channel-level inherited value.
func (m *NotifyPreferenceMatrix) SetChannelDefault(channel string, enabled bool) error {
	if blank(channel) {
		return ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	channelRegistered := m.channels[channel]
	if !channelRegistered && len(m.channels) >= m.cfg.MaxChannels {
		return ErrChannelLimit
	}

	m.channelDefaults[channel] = enabled
	if !channelRegistered {
		m.channels[channel] = true
	}
	return nil
}

// Resolve returns the effective value and its winning source.
func (m *NotifyPreferenceMatrix) Resolve(userID, category, channel string) (Resolution, error) {
	if invalidUserCategoryChannel(userID, category, channel) {
		return Resolution{}, ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	return m.resolveLocked(userID, category, channel), nil
}

// LockCategory prevents further user writes for one user and category.
func (m *NotifyPreferenceMatrix) LockCategory(userID, category string) error {
	if invalidUserCategory(userID, category) {
		return ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.lockedLocked(userID, category) {
		return nil
	}

	if m.lockedCategories[userID] == nil {
		m.lockedCategories[userID] = make(map[string]bool)
	}
	m.lockedCategories[userID][category] = true
	return nil
}

// UnlockCategory lifts the organization lock of one user and category.
func (m *NotifyPreferenceMatrix) UnlockCategory(userID, category string) error {
	if invalidUserCategory(userID, category) {
		return ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if locked := m.lockedCategories[userID]; locked != nil {
		delete(locked, category)
		if len(locked) == 0 {
			delete(m.lockedCategories, userID)
		}
	}
	return nil
}

// Locked reports whether one user and category is organization locked.
func (m *NotifyPreferenceMatrix) Locked(userID, category string) bool {
	if invalidUserCategory(userID, category) {
		return false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	return m.lockedLocked(userID, category)
}

// Explain returns the four source layers behind one resolution.
func (m *NotifyPreferenceMatrix) Explain(userID, category, channel string) (Explanation, error) {
	if invalidUserCategoryChannel(userID, category, channel) {
		return Explanation{}, ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	organizationValue, organizationPresent := m.orgPolicies[channelPolicyKey{category: category, channel: channel}]
	userValue, userPresent := m.userCells[preferenceKey{user: userID, category: category, channel: channel}]
	categoryValue, categoryPresent := m.categoryDefaults[category]
	channelValue, channelPresent := m.channelDefaults[channel]

	resolution := m.resolveLocked(userID, category, channel)
	layers := []Layer{
		{Level: SourceOrg, Value: organizationValue, Present: organizationPresent, Selected: resolution.Source == SourceOrg},
		{Level: SourceUser, Value: userValue, Present: userPresent, Selected: resolution.Source == SourceUser},
		{Level: SourceCategory, Value: categoryValue, Present: categoryPresent, Selected: resolution.Source == SourceCategory},
		{Level: SourceChannel, Value: channelValue, Present: channelPresent, Selected: resolution.Source == SourceChannel},
	}

	return Explanation{
		UserID:   userID,
		Category: category,
		Channel:  channel,
		Enabled:  resolution.Enabled,
		Source:   resolution.Source,
		Locked:   resolution.Locked,
		Layers:   layers,
	}, nil
}

// GetMatrix returns every registered cell of one user ordered by category and channel.
func (m *NotifyPreferenceMatrix) GetMatrix(userID string) ([]MatrixCell, error) {
	if blank(userID) {
		return nil, ErrInvalidPreference
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	categories := m.userCategoriesLocked(userID)
	channels := make([]string, 0, len(m.channels))
	for channel := range m.channels {
		channels = append(channels, channel)
	}
	sort.Strings(categories)
	sort.Strings(channels)

	cells := make([]MatrixCell, 0, len(categories)*len(channels))
	for _, category := range categories {
		for _, channel := range channels {
			resolution := m.resolveLocked(userID, category, channel)
			cells = append(cells, MatrixCell{
				Category: category,
				Channel:  channel,
				Enabled:  resolution.Enabled,
				Source:   resolution.Source,
				Locked:   resolution.Locked,
			})
		}
	}
	return cells, nil
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func invalidUserCategory(userID, category string) bool {
	return blank(userID) || blank(category)
}

func invalidCategoryChannel(category, channel string) bool {
	return blank(category) || blank(channel)
}

func invalidUserCategoryChannel(userID, category, channel string) bool {
	return invalidUserCategory(userID, category) || blank(channel)
}

func (m *NotifyPreferenceMatrix) lockedLocked(userID, category string) bool {
	return m.lockedCategories[userID] != nil && m.lockedCategories[userID][category]
}

func (m *NotifyPreferenceMatrix) categoryRegisteredLocked(userID, category string) bool {
	if m.userCategories[userID] != nil && m.userCategories[userID][category] {
		return true
	}
	return m.lockedLocked(userID, category)
}

func (m *NotifyPreferenceMatrix) categoryCountLocked(userID string) int {
	return len(m.userCategories[userID])
}

func (m *NotifyPreferenceMatrix) registerCategoryLocked(userID, category string) {
	if m.userCategories[userID] == nil {
		m.userCategories[userID] = make(map[string]bool)
	}
	m.userCategories[userID][category] = true
}

func (m *NotifyPreferenceMatrix) userCategoriesLocked(userID string) []string {
	seen := make(map[string]bool)
	for category := range m.userCategories[userID] {
		seen[category] = true
	}
	for category := range m.lockedCategories[userID] {
		seen[category] = true
	}

	categories := make([]string, 0, len(seen))
	for category := range seen {
		categories = append(categories, category)
	}
	return categories
}

func (m *NotifyPreferenceMatrix) resolveLocked(userID, category, channel string) Resolution {
	resolution := Resolution{
		UserID:   userID,
		Category: category,
		Channel:  channel,
		Enabled:  false,
		Source:   SourceChannel,
		Locked:   m.lockedLocked(userID, category),
	}

	if value, present := m.orgPolicies[channelPolicyKey{category: category, channel: channel}]; present {
		resolution.Enabled = value
		resolution.Source = SourceOrg
		return resolution
	}
	if value, present := m.userCells[preferenceKey{user: userID, category: category, channel: channel}]; present {
		resolution.Enabled = value
		resolution.Source = SourceUser
		return resolution
	}
	if value, present := m.categoryDefaults[category]; present {
		resolution.Enabled = value
		resolution.Source = SourceCategory
		return resolution
	}
	if value, present := m.channelDefaults[channel]; present {
		resolution.Enabled = value
		resolution.Source = SourceChannel
	}
	return resolution
}
