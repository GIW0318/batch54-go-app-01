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
	ErrInvalidTenant      = errors.New("invalid tenant id")
	ErrInvalidDomain      = errors.New("invalid external domain")
	ErrInvalidResource    = errors.New("invalid share resource")
	ErrInvalidLevel       = errors.New("invalid permission level")
	ErrLevelExceedsDomain = errors.New("permission level exceeds domain maximum")
	ErrDomainNotFound     = errors.New("domain not found")
	ErrDomainNotVerified  = errors.New("domain is not verified")
	ErrDomainRemoved      = errors.New("domain has been removed")
	ErrDomainLimit        = errors.New("tenant domain limit reached")
	ErrInvalidTTL         = errors.New("invalid verification or exception ttl")
	ErrStateConflict      = errors.New("domain or exception state conflict")
	ErrExceptionExists    = errors.New("domain exception already exists")
	ErrExceptionNotFound  = errors.New("domain exception not found")
	ErrExceptionLimit     = errors.New("resource exception limit reached")
	ErrBadSnapshot        = errors.New("malformed share snapshot")
)

// Domain verification states.
const (
	DomainStatePending  = "pending"
	DomainStateVerified = "verified"
	DomainStatePaused   = "paused"
	DomainStateExpired  = "expired"
	DomainStateRemoved  = "removed"
)

// Domain exception states.
const (
	ExceptionStateActive  = "active"
	ExceptionStateExpired = "expired"
	ExceptionStateRevoked = "revoked"
)

// ShareConfig carries the tenant and resource ceilings.
type ShareConfig struct {
	MaxDomainsPerTenant      int
	MaxExceptionsPerResource int
}

// DomainEntry is one externally verified partner domain.
type DomainEntry struct {
	TenantID      string
	Domain        string
	State         string
	MaxLevel      int
	DefaultLevel  int
	VerifiedUntil time.Time
	UpdatedAt     time.Time
}

// DomainException raises or lowers one resource permission for one domain.
type DomainException struct {
	TenantID  string
	Resource  string
	Domain    string
	Level     int
	State     string
	ExpiresAt time.Time
	CreatedAt time.Time
}

// ShareAccess is the real-time access verdict of one external share check.
type ShareAccess struct {
	Allowed  bool
	Level    int
	Reason   string
	Resource string
	Domain   string
}

// ShareDomainException evaluates domain verification and resource exceptions on
// every external share access instead of caching a single invalidation marker.
type ShareDomainException struct {
	mu         sync.RWMutex
	cfg        ShareConfig
	now        time.Time
	domains    map[domainKey]domainRecord
	exceptions map[exceptionKey]exceptionRecord
}

type domainKey struct {
	tenantID string
	domain   string
}

type exceptionKey struct {
	tenantID string
	resource string
	domain   string
}

type domainRecord struct {
	entry      DomainEntry
	submitted  bool
	generation uint64
}

type exceptionRecord struct {
	entry      DomainException
	generation uint64
}

// NewShareDomainException builds an empty share directory with the given ceilings.
func NewShareDomainException(cfg ShareConfig) *ShareDomainException {
	return &ShareDomainException{
		cfg:        cfg,
		now:        time.Now(),
		domains:    make(map[domainKey]domainRecord),
		exceptions: make(map[exceptionKey]exceptionRecord),
	}
}

// Config returns the ceilings the directory was built with.
func (s *ShareDomainException) Config() ShareConfig {
	return s.cfg
}

// SetNow moves the directory clock used by every access check.
func (s *ShareDomainException) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// RegisterDomain records a partner domain in the pending verification state.
func (s *ShareDomainException) RegisterDomain(tenantID, domain string, maxLevel, defaultLevel int) (DomainEntry, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainEntry{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainEntry{}, err
	}
	if maxLevel < 1 || maxLevel > 3 || defaultLevel < 1 {
		return DomainEntry{}, ErrInvalidLevel
	}
	if defaultLevel > maxLevel {
		return DomainEntry{}, ErrLevelExceedsDomain
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := domainKey{tenantID: tenantID, domain: domain}
	if existing, ok := s.domains[key]; ok {
		existing.entry.MaxLevel = maxLevel
		existing.entry.DefaultLevel = defaultLevel
		existing.entry.State = DomainStatePending
		existing.entry.VerifiedUntil = time.Time{}
		existing.entry.UpdatedAt = s.now
		existing.submitted = false
		s.domains[key] = existing
		return existing.entry, nil
	}

	if s.tenantDomainCountLocked(tenantID) >= s.cfg.MaxDomainsPerTenant {
		return DomainEntry{}, ErrDomainLimit
	}

	entry := DomainEntry{
		TenantID:     tenantID,
		Domain:       domain,
		State:        DomainStatePending,
		MaxLevel:     maxLevel,
		DefaultLevel: defaultLevel,
		UpdatedAt:    s.now,
	}
	s.domains[key] = domainRecord{entry: entry}
	return entry, nil
}

// SubmitVerification requests verification for a pending or expired domain.
func (s *ShareDomainException) SubmitVerification(tenantID, domain string) (DomainEntry, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainEntry{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainEntry{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := domainKey{tenantID: tenantID, domain: domain}
	record, ok := s.domains[key]
	if !ok {
		return DomainEntry{}, ErrDomainNotFound
	}

	state := effectiveDomainState(record, s.now)
	switch state {
	case DomainStatePending:
		if record.submitted {
			return DomainEntry{}, ErrStateConflict
		}
	case DomainStateExpired:
		record.submitted = false
	default:
		return DomainEntry{}, ErrStateConflict
	}

	record.entry.State = DomainStatePending
	record.entry.VerifiedUntil = time.Time{}
	record.entry.UpdatedAt = s.now
	record.submitted = true
	s.domains[key] = record
	return record.entry, nil
}

// ConfirmVerification marks a submitted domain verified until now plus the TTL.
func (s *ShareDomainException) ConfirmVerification(tenantID, domain string, validFor time.Duration) (DomainEntry, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainEntry{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainEntry{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := domainKey{tenantID: tenantID, domain: domain}
	record, ok := s.domains[key]
	if !ok {
		return DomainEntry{}, ErrDomainNotFound
	}
	if effectiveDomainState(record, s.now) != DomainStatePending || !record.submitted {
		return DomainEntry{}, ErrStateConflict
	}
	if validFor <= 0 {
		return DomainEntry{}, ErrInvalidTTL
	}

	record.entry.State = DomainStateVerified
	record.entry.VerifiedUntil = s.now.Add(validFor)
	record.entry.UpdatedAt = s.now
	record.submitted = false
	s.domains[key] = record
	return record.entry, nil
}

// PauseDomain suspends a verified domain without deleting it.
func (s *ShareDomainException) PauseDomain(tenantID, domain string) (DomainEntry, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainEntry{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainEntry{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := domainKey{tenantID: tenantID, domain: domain}
	record, ok := s.domains[key]
	if !ok {
		return DomainEntry{}, ErrDomainNotFound
	}
	if effectiveDomainState(record, s.now) != DomainStateVerified {
		return DomainEntry{}, ErrStateConflict
	}

	record.entry.State = DomainStatePaused
	record.entry.UpdatedAt = s.now
	s.domains[key] = record
	return record.entry, nil
}

// RemoveDomain removes a domain; its exceptions stop granting access immediately.
func (s *ShareDomainException) RemoveDomain(tenantID, domain string) (DomainEntry, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainEntry{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainEntry{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := domainKey{tenantID: tenantID, domain: domain}
	record, ok := s.domains[key]
	if !ok {
		return DomainEntry{}, ErrDomainNotFound
	}
	if effectiveDomainState(record, s.now) == DomainStateRemoved {
		return DomainEntry{}, ErrStateConflict
	}

	record.entry.State = DomainStateRemoved
	record.entry.UpdatedAt = s.now
	record.submitted = false
	record.generation++
	s.domains[key] = record
	return record.entry, nil
}

// RequestException registers one resource exception under the domain maximum.
func (s *ShareDomainException) RequestException(tenantID, resource, domain string, level int, ttl time.Duration) (DomainException, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainException{}, err
	}
	if err := validateResource(resource); err != nil {
		return DomainException{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainException{}, err
	}
	if level <= 0 {
		return DomainException{}, ErrInvalidLevel
	}
	if ttl <= 0 {
		return DomainException{}, ErrInvalidTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	domainRecord, ok := s.domains[domainKey{tenantID: tenantID, domain: domain}]
	if !ok {
		return DomainException{}, ErrDomainNotFound
	}
	switch effectiveDomainState(domainRecord, s.now) {
	case DomainStateVerified:
	case DomainStateRemoved:
		return DomainException{}, ErrDomainRemoved
	default:
		return DomainException{}, ErrDomainNotVerified
	}
	if level > domainRecord.entry.MaxLevel {
		return DomainException{}, ErrLevelExceedsDomain
	}

	key := exceptionKey{tenantID: tenantID, resource: resource, domain: domain}
	if _, ok := s.exceptions[key]; ok {
		return DomainException{}, ErrExceptionExists
	}
	if s.resourceExceptionCountLocked(tenantID, resource) >= s.cfg.MaxExceptionsPerResource {
		return DomainException{}, ErrExceptionLimit
	}

	entry := DomainException{
		TenantID:  tenantID,
		Resource:  resource,
		Domain:    domain,
		Level:     level,
		State:     ExceptionStateActive,
		ExpiresAt: s.now.Add(ttl),
		CreatedAt: s.now,
	}
	s.exceptions[key] = exceptionRecord{entry: entry, generation: domainRecord.generation}
	return entry, nil
}

// RevokeException revokes an active exception.
func (s *ShareDomainException) RevokeException(tenantID, resource, domain string) (DomainException, error) {
	if err := validateTenant(tenantID); err != nil {
		return DomainException{}, err
	}
	if err := validateResource(resource); err != nil {
		return DomainException{}, err
	}
	if err := validateDomain(domain); err != nil {
		return DomainException{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := exceptionKey{tenantID: tenantID, resource: resource, domain: domain}
	record, ok := s.exceptions[key]
	if !ok {
		return DomainException{}, ErrExceptionNotFound
	}
	if effectiveExceptionState(record, s.now) != ExceptionStateActive {
		return DomainException{}, ErrStateConflict
	}

	record.entry.State = ExceptionStateRevoked
	s.exceptions[key] = record
	return record.entry, nil
}

// CheckShare reads the current domain state and active exception on every call.
func (s *ShareDomainException) CheckShare(tenantID, resource, domain string) (ShareAccess, error) {
	if err := validateTenant(tenantID); err != nil {
		return ShareAccess{Resource: resource, Domain: domain}, err
	}
	if err := validateResource(resource); err != nil {
		return ShareAccess{Resource: resource, Domain: domain}, err
	}
	if err := validateDomain(domain); err != nil {
		return ShareAccess{Resource: resource, Domain: domain}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	access, _, err := s.evaluateLocked(tenantID, resource, domain)
	return access, err
}

// EffectiveLevel returns the level an external share would receive right now.
func (s *ShareDomainException) EffectiveLevel(tenantID, resource, domain string) (int, error) {
	if err := validateTenant(tenantID); err != nil {
		return 0, err
	}
	if err := validateResource(resource); err != nil {
		return 0, err
	}
	if err := validateDomain(domain); err != nil {
		return 0, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	access, state, err := s.evaluateLocked(tenantID, resource, domain)
	if err != nil {
		return 0, err
	}
	if access.Allowed {
		return access.Level, nil
	}
	if state == "" {
		return 0, ErrDomainNotFound
	}
	if state == DomainStateRemoved {
		return 0, ErrDomainRemoved
	}
	return 0, ErrDomainNotVerified
}

// DomainState returns a copy of one domain entry.
func (s *ShareDomainException) DomainState(tenantID, domain string) (DomainEntry, bool) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(domain) == "" {
		return DomainEntry{}, false
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.domains[domainKey{tenantID: tenantID, domain: domain}]
	if !ok {
		return DomainEntry{}, false
	}
	entry := record.entry
	entry.State = effectiveDomainState(record, s.now)
	return entry, true
}

// Exceptions returns the exceptions recorded for one tenant resource.
func (s *ShareDomainException) Exceptions(tenantID, resource string) []DomainException {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(resource) == "" {
		return nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]DomainException, 0)
	for key, record := range s.exceptions {
		if key.tenantID != tenantID || key.resource != resource {
			continue
		}
		entry := record.entry
		entry.State = effectiveExceptionState(record, s.now)
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CreatedAt.Equal(entries[j].CreatedAt) {
			return entries[i].Domain < entries[j].Domain
		}
		return entries[i].CreatedAt.Before(entries[j].CreatedAt)
	})
	return entries
}

// Snapshot serialises domains, exceptions and their absolute expiry times.
func (s *ShareDomainException) Snapshot() ([]byte, error) {
	s.mu.RLock()
	payload := snapshotPayload{
		Domains:    make([]snapshotDomain, 0, len(s.domains)),
		Exceptions: make([]snapshotException, 0, len(s.exceptions)),
	}
	for _, record := range s.domains {
		payload.Domains = append(payload.Domains, snapshotDomain{
			DomainEntry: record.entry,
			Submitted:   record.submitted,
			Generation:  record.generation,
		})
	}
	for _, record := range s.exceptions {
		payload.Exceptions = append(payload.Exceptions, snapshotException{
			DomainException: record.entry,
			Generation:      record.generation,
		})
	}
	s.mu.RUnlock()

	sort.Slice(payload.Domains, func(i, j int) bool {
		if payload.Domains[i].TenantID == payload.Domains[j].TenantID {
			return payload.Domains[i].Domain < payload.Domains[j].Domain
		}
		return payload.Domains[i].TenantID < payload.Domains[j].TenantID
	})
	sort.Slice(payload.Exceptions, func(i, j int) bool {
		left := payload.Exceptions[i]
		right := payload.Exceptions[j]
		if left.TenantID != right.TenantID {
			return left.TenantID < right.TenantID
		}
		if left.Resource != right.Resource {
			return left.Resource < right.Resource
		}
		return left.Domain < right.Domain
	})
	return json.Marshal(payload)
}

// Restore replaces the directory content with a snapshot payload.
func (s *ShareDomainException) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload.Domains == nil || payload.Exceptions == nil {
		return ErrBadSnapshot
	}

	domains := make(map[domainKey]domainRecord, len(payload.Domains))
	for _, snapshot := range payload.Domains {
		entry := snapshot.DomainEntry
		if !validDomainEntry(entry) {
			return ErrBadSnapshot
		}
		key := domainKey{tenantID: entry.TenantID, domain: entry.Domain}
		if _, exists := domains[key]; exists {
			return ErrBadSnapshot
		}
		domains[key] = domainRecord{
			entry:      entry,
			submitted:  snapshot.Submitted,
			generation: snapshot.Generation,
		}
	}

	tenantCounts := make(map[string]int)
	for key := range domains {
		tenantCounts[key.tenantID]++
	}
	for _, count := range tenantCounts {
		if count > s.cfg.MaxDomainsPerTenant {
			return ErrBadSnapshot
		}
	}

	exceptions := make(map[exceptionKey]exceptionRecord, len(payload.Exceptions))
	resourceCounts := make(map[string]int)
	for _, snapshot := range payload.Exceptions {
		entry := snapshot.DomainException
		if !validDomainException(entry) {
			return ErrBadSnapshot
		}
		if _, ok := domains[domainKey{tenantID: entry.TenantID, domain: entry.Domain}]; !ok {
			return ErrBadSnapshot
		}
		key := exceptionKey{tenantID: entry.TenantID, resource: entry.Resource, domain: entry.Domain}
		if _, exists := exceptions[key]; exists {
			return ErrBadSnapshot
		}
		exceptions[key] = exceptionRecord{entry: entry, generation: snapshot.Generation}
		resourceCounts[entry.TenantID+"\x00"+entry.Resource]++
	}
	for _, count := range resourceCounts {
		if count > s.cfg.MaxExceptionsPerResource {
			return ErrBadSnapshot
		}
	}

	s.mu.Lock()
	s.domains = domains
	s.exceptions = exceptions
	s.mu.Unlock()
	return nil
}

type snapshotPayload struct {
	Domains    []snapshotDomain    `json:"domains"`
	Exceptions []snapshotException `json:"exceptions"`
}

type snapshotDomain struct {
	DomainEntry
	Submitted  bool   `json:"submitted"`
	Generation uint64 `json:"generation"`
}

type snapshotException struct {
	DomainException
	Generation uint64 `json:"generation"`
}

func validateTenant(tenantID string) error {
	if strings.TrimSpace(tenantID) == "" {
		return ErrInvalidTenant
	}
	return nil
}

func validateDomain(domain string) error {
	if strings.TrimSpace(domain) == "" {
		return ErrInvalidDomain
	}
	return nil
}

func validateResource(resource string) error {
	if strings.TrimSpace(resource) == "" {
		return ErrInvalidResource
	}
	return nil
}

func effectiveDomainState(record domainRecord, now time.Time) string {
	entry := record.entry
	switch entry.State {
	case DomainStateRemoved:
		return DomainStateRemoved
	case DomainStateVerified, DomainStatePaused:
		if entry.VerifiedUntil.IsZero() || !now.Before(entry.VerifiedUntil) {
			return DomainStateExpired
		}
	}
	return entry.State
}

func effectiveExceptionState(record exceptionRecord, now time.Time) string {
	if record.entry.State == ExceptionStateRevoked {
		return ExceptionStateRevoked
	}
	if record.entry.State == ExceptionStateExpired || record.entry.ExpiresAt.IsZero() || !now.Before(record.entry.ExpiresAt) {
		return ExceptionStateExpired
	}
	return ExceptionStateActive
}

func (s *ShareDomainException) evaluateLocked(tenantID, resource, domain string) (ShareAccess, string, error) {
	access := ShareAccess{Resource: resource, Domain: domain}
	record, ok := s.domains[domainKey{tenantID: tenantID, domain: domain}]
	if !ok {
		access.Reason = "domain not found"
		return access, "", nil
	}

	state := effectiveDomainState(record, s.now)
	access.Reason = state
	switch state {
	case DomainStatePending, DomainStatePaused, DomainStateExpired, DomainStateRemoved:
		return access, state, nil
	case DomainStateVerified:
	default:
		return access, state, nil
	}

	level := record.entry.DefaultLevel
	access.Reason = "default"
	if exception, ok := s.exceptions[exceptionKey{tenantID: tenantID, resource: resource, domain: domain}]; ok {
		if exception.generation == record.generation && effectiveExceptionState(exception, s.now) == ExceptionStateActive {
			level = exception.entry.Level
			access.Reason = "exception"
		}
	}
	if level > record.entry.MaxLevel {
		level = record.entry.MaxLevel
	}
	if level < 0 {
		level = 0
	}
	access.Allowed = true
	access.Level = level
	return access, state, nil
}

func (s *ShareDomainException) tenantDomainCountLocked(tenantID string) int {
	count := 0
	for key := range s.domains {
		if key.tenantID == tenantID {
			count++
		}
	}
	return count
}

func (s *ShareDomainException) resourceExceptionCountLocked(tenantID, resource string) int {
	count := 0
	for key := range s.exceptions {
		if key.tenantID == tenantID && key.resource == resource {
			count++
		}
	}
	return count
}

func validDomainEntry(entry DomainEntry) bool {
	if strings.TrimSpace(entry.TenantID) == "" || strings.TrimSpace(entry.Domain) == "" {
		return false
	}
	if entry.MaxLevel < 1 || entry.MaxLevel > 3 || entry.DefaultLevel < 1 || entry.DefaultLevel > entry.MaxLevel {
		return false
	}
	switch entry.State {
	case DomainStatePending, DomainStateVerified, DomainStatePaused, DomainStateExpired, DomainStateRemoved:
	default:
		return false
	}
	if (entry.State == DomainStateVerified || entry.State == DomainStatePaused) && entry.VerifiedUntil.IsZero() {
		return false
	}
	return true
}

func validDomainException(entry DomainException) bool {
	if strings.TrimSpace(entry.TenantID) == "" || strings.TrimSpace(entry.Resource) == "" || strings.TrimSpace(entry.Domain) == "" {
		return false
	}
	if entry.Level < 1 || entry.Level > 3 || entry.ExpiresAt.IsZero() {
		return false
	}
	switch entry.State {
	case ExceptionStateActive, ExceptionStateExpired, ExceptionStateRevoked:
		return true
	default:
		return false
	}
}
