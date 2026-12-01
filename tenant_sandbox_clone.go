package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCloneID        = errors.New("invalid clone id")
	ErrInvalidTenantID       = errors.New("invalid tenant id")
	ErrInvalidDomain         = errors.New("invalid data domain")
	ErrInvalidField          = errors.New("invalid field name")
	ErrInvalidRecord         = errors.New("invalid source record")
	ErrInvalidEmail          = errors.New("invalid member email")
	ErrInvalidTTL            = errors.New("invalid sandbox ttl")
	ErrInvalidIntegration    = errors.New("invalid integration binding")
	ErrCloneExists           = errors.New("clone already exists")
	ErrCloneNotFound         = errors.New("clone not found")
	ErrStateConflict         = errors.New("clone state conflict")
	ErrDomainNotFound        = errors.New("data domain not found")
	ErrDomainBlocked         = errors.New("data domain is blocked")
	ErrUnregisteredField     = errors.New("unregistered field in data domain")
	ErrDomainsPending        = errors.New("data domains are not verified yet")
	ErrMaskCoverage          = errors.New("masking coverage check failed")
	ErrSandboxNotReady       = errors.New("sandbox is not ready")
	ErrSandboxNotFound       = errors.New("sandbox not found")
	ErrSandboxQuota          = errors.New("active sandbox quota reached for source tenant")
	ErrMemberExists          = errors.New("sandbox member already exists")
	ErrIntegrationNotFound   = errors.New("integration binding not found")
	ErrProductionIntegration = errors.New("integration target is not the isolated substitute")
	ErrBadSnapshot           = errors.New("malformed sandbox snapshot")
)

// Clone job states.
const (
	CloneStateRequested    = "requested"
	CloneStateSnapshotting = "snapshotting"
	CloneStateMasking      = "masking"
	CloneStateProvisioning = "provisioning"
	CloneStateReady        = "ready"
	CloneStateExpired      = "expired"
	CloneStateReclaimed    = "reclaimed"
	CloneStateAborted      = "aborted"
)

// Data domain states.
const (
	DomainStatePending  = "pending"
	DomainStateMasked   = "masked"
	DomainStateVerified = "verified"
	DomainStateBlocked  = "blocked"
)

// Sandbox tenant states.
const (
	SandboxStateProvisioning = "provisioning"
	SandboxStateReady        = "ready"
	SandboxStateExpired      = "expired"
	SandboxStateReclaimed    = "reclaimed"
)

const (
	MaskedValue     = "***"
	snapshotVersion = 1
)

// SandboxConfig carries the hard limits of the clone pipeline.
type SandboxConfig struct {
	MaxActiveSandboxesPerSource int
	MaxSandboxTTL               time.Duration
	SandboxEmailDomain          string
	IsolatedIntegrationHost     string
}

// SourceRecord is one record of a source tenant data domain.
type SourceRecord struct {
	RecordID string
	Values   map[string]string
}

// DomainStatus is the masking state of one data domain inside a clone.
type DomainStatus struct {
	Domain             string
	State              string
	Records            int
	MaskedFields       int
	UnregisteredFields []string
}

// CloneJob is one production to sandbox clone.
type CloneJob struct {
	CloneID         string
	SourceTenantID  string
	State           string
	TTL             time.Duration
	Domains         []DomainStatus
	SnapshotAt      time.Time
	SandboxTenantID string
	BlockedFields   []string
	Reason          string
	CreatedAt       time.Time
}

// SandboxTenant is the isolated tenant provisioned from a clone.
type SandboxTenant struct {
	CloneID          string
	SandboxTenantID  string
	State            string
	ExpiresAt        time.Time
	MemberCount      int
	IntegrationCount int
	ReclaimedReason  string
}

// SandboxMember is one member registered inside a sandbox tenant.
type SandboxMember struct {
	CloneID  string
	MemberID string
	Email    string
}

// IntegrationBinding is one external integration registered on a sandbox.
type IntegrationBinding struct {
	CloneID   string
	Name      string
	TargetURL string
	Isolated  bool
}

// TenantSandboxClone clones a production tenant into an isolated sandbox.
type TenantSandboxClone struct {
	mu              sync.Mutex
	cfg             SandboxConfig
	now             time.Time
	rules           map[string]map[string]bool
	source          map[string]map[string][]SourceRecord
	retired         map[string]bool
	clones          map[string]*CloneJob
	sandboxes       map[string]*SandboxTenant
	members         map[string][]*SandboxMember
	bindings        map[string][]*IntegrationBinding
	snapshots       map[string]map[string][]SourceRecord
	projections     map[string]map[string]map[string]map[string]string
	memberSequences map[string]int
}

type persistedSnapshot struct {
	Version         int                                                `json:"version"`
	Now             time.Time                                          `json:"now"`
	Config          SandboxConfig                                      `json:"config"`
	Rules           map[string]map[string]bool                         `json:"rules"`
	Source          map[string]map[string][]SourceRecord               `json:"source"`
	Retired         map[string]bool                                    `json:"retired"`
	Clones          []CloneJob                                         `json:"clones"`
	Sandboxes       []SandboxTenant                                    `json:"sandboxes"`
	Members         map[string][]SandboxMember                         `json:"members"`
	Bindings        map[string][]IntegrationBinding                    `json:"bindings"`
	Snapshots       map[string]map[string][]SourceRecord               `json:"snapshots"`
	Projections     map[string]map[string]map[string]map[string]string `json:"projections"`
	MemberSequences map[string]int                                     `json:"member_sequences"`
}

// NewTenantSandboxClone builds an empty clone pipeline.
func NewTenantSandboxClone(cfg SandboxConfig) *TenantSandboxClone {
	return &TenantSandboxClone{
		cfg:             cfg,
		now:             time.Now(),
		rules:           make(map[string]map[string]bool),
		source:          make(map[string]map[string][]SourceRecord),
		retired:         make(map[string]bool),
		clones:          make(map[string]*CloneJob),
		sandboxes:       make(map[string]*SandboxTenant),
		members:         make(map[string][]*SandboxMember),
		bindings:        make(map[string][]*IntegrationBinding),
		snapshots:       make(map[string]map[string][]SourceRecord),
		projections:     make(map[string]map[string]map[string]map[string]string),
		memberSequences: make(map[string]int),
	}
}

// Config returns the limits the pipeline was built with.
func (c *TenantSandboxClone) Config() SandboxConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetNow moves the pipeline clock used for snapshots and expiry.
func (c *TenantSandboxClone) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func blankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneSourceRecords(records []SourceRecord) []SourceRecord {
	copied := make([]SourceRecord, 0, len(records))
	for _, record := range records {
		values := make(map[string]string, len(record.Values))
		for field, value := range record.Values {
			values[field] = value
		}
		copied = append(copied, SourceRecord{RecordID: record.RecordID, Values: values})
	}
	return copied
}

func sortedFieldSet(fields map[string]struct{}) []string {
	result := make([]string, 0, len(fields))
	for field := range fields {
		result = append(result, field)
	}
	sort.Strings(result)
	return result
}

func domainStatusView(status *DomainStatus) DomainStatus {
	view := *status
	view.UnregisteredFields = append([]string(nil), status.UnregisteredFields...)
	return view
}

func cloneJobView(job *CloneJob) CloneJob {
	view := *job
	view.Domains = make([]DomainStatus, len(job.Domains))
	for i := range job.Domains {
		view.Domains[i] = domainStatusView(&job.Domains[i])
	}
	view.BlockedFields = append([]string(nil), job.BlockedFields...)
	return view
}

func findDomainStatus(job *CloneJob, domain string) *DomainStatus {
	for i := range job.Domains {
		if job.Domains[i].Domain == domain {
			return &job.Domains[i]
		}
	}
	return nil
}

func (c *TenantSandboxClone) ttlAllowed(ttl time.Duration) bool {
	return ttl > 0 && ttl <= c.cfg.MaxSandboxTTL
}

func (c *TenantSandboxClone) activeSandboxCount(sourceTenantID string) int {
	count := 0
	for cloneID, sandbox := range c.sandboxes {
		job := c.clones[cloneID]
		if job == nil || job.SourceTenantID != sourceTenantID {
			continue
		}
		if sandbox.State == SandboxStateProvisioning || sandbox.State == SandboxStateReady {
			count++
		}
	}
	return count
}

func (c *TenantSandboxClone) rebuildBlockedFields(job *CloneJob) {
	fields := make(map[string]struct{})
	for _, domain := range job.Domains {
		if domain.State != DomainStateBlocked {
			continue
		}
		for _, field := range domain.UnregisteredFields {
			fields[field] = struct{}{}
		}
	}
	job.BlockedFields = sortedFieldSet(fields)
}

func (c *TenantSandboxClone) missingRuleFields(domain string, records []SourceRecord) []string {
	fields := make(map[string]struct{})
	for _, record := range records {
		for field := range record.Values {
			if _, registered := c.rules[domain][field]; !registered {
				fields[field] = struct{}{}
			}
		}
	}
	return sortedFieldSet(fields)
}

// RegisterMaskRule records whether one domain field is sensitive.
func (c *TenantSandboxClone) RegisterMaskRule(domain, field string, sensitive bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if blankIdentifier(domain) {
		return ErrInvalidDomain
	}
	if blankIdentifier(field) {
		return ErrInvalidField
	}
	if c.rules[domain] == nil {
		c.rules[domain] = make(map[string]bool)
	}
	c.rules[domain][field] = sensitive
	return nil
}

// LoadSourceDomain replaces the source records of one tenant data domain.
func (c *TenantSandboxClone) LoadSourceDomain(tenantID, domain string, records []SourceRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if blankIdentifier(tenantID) {
		return ErrInvalidTenantID
	}
	if blankIdentifier(domain) {
		return ErrInvalidDomain
	}

	seenRecords := make(map[string]struct{}, len(records))
	copiedRecords := make([]SourceRecord, 0, len(records))
	for _, record := range records {
		if blankIdentifier(record.RecordID) {
			return ErrInvalidRecord
		}
		if _, duplicate := seenRecords[record.RecordID]; duplicate {
			return ErrInvalidRecord
		}
		seenRecords[record.RecordID] = struct{}{}
		copiedRecords = append(copiedRecords, cloneSourceRecords([]SourceRecord{record})[0])
	}

	if c.source[tenantID] == nil {
		c.source[tenantID] = make(map[string][]SourceRecord)
	}
	c.source[tenantID][domain] = copiedRecords
	return nil
}

// RequestClone opens a clone job for a production tenant.
func (c *TenantSandboxClone) RequestClone(cloneID, sourceTenantID string, domains []string, ttl time.Duration) (CloneJob, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if blankIdentifier(cloneID) {
		return CloneJob{}, ErrInvalidCloneID
	}
	if blankIdentifier(sourceTenantID) {
		return CloneJob{}, ErrInvalidTenantID
	}
	if len(domains) == 0 {
		return CloneJob{}, ErrInvalidDomain
	}

	selectedDomains := make([]string, 0, len(domains))
	seenDomains := make(map[string]struct{}, len(domains))
	for _, domain := range domains {
		if blankIdentifier(domain) {
			return CloneJob{}, ErrInvalidDomain
		}
		if _, duplicate := seenDomains[domain]; duplicate {
			continue
		}
		seenDomains[domain] = struct{}{}
		if _, loaded := c.source[sourceTenantID][domain]; !loaded {
			return CloneJob{}, ErrDomainNotFound
		}
		selectedDomains = append(selectedDomains, domain)
	}

	if !c.ttlAllowed(ttl) {
		return CloneJob{}, ErrInvalidTTL
	}
	if _, exists := c.clones[cloneID]; exists {
		return CloneJob{}, ErrCloneExists
	}
	if c.activeSandboxCount(sourceTenantID) >= c.cfg.MaxActiveSandboxesPerSource {
		return CloneJob{}, ErrSandboxQuota
	}

	job := &CloneJob{
		CloneID:        cloneID,
		SourceTenantID: sourceTenantID,
		State:          CloneStateRequested,
		TTL:            ttl,
		Domains:        make([]DomainStatus, 0, len(selectedDomains)),
		CreatedAt:      c.now,
	}
	for _, domain := range selectedDomains {
		job.Domains = append(job.Domains, DomainStatus{Domain: domain, State: DomainStatePending})
	}
	c.clones[cloneID] = job
	return cloneJobView(job), nil
}

// AdvanceSnapshot walks a clone through snapshotting into masking.
func (c *TenantSandboxClone) AdvanceSnapshot(cloneID string) (CloneJob, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return CloneJob{}, ErrCloneNotFound
	}

	switch job.State {
	case CloneStateRequested:
		replica := make(map[string][]SourceRecord, len(job.Domains))
		for _, domainStatus := range job.Domains {
			sourceRecords := c.source[job.SourceTenantID][domainStatus.Domain]
			if sourceRecords == nil {
				return CloneJob{}, ErrDomainNotFound
			}
			replica[domainStatus.Domain] = cloneSourceRecords(sourceRecords)
		}
		c.snapshots[cloneID] = replica
		job.SnapshotAt = c.now
		job.State = CloneStateSnapshotting
		return cloneJobView(job), nil

	case CloneStateSnapshotting:
		if c.snapshots[cloneID] == nil {
			return CloneJob{}, ErrStateConflict
		}
		job.State = CloneStateMasking
		return cloneJobView(job), nil

	default:
		return CloneJob{}, ErrStateConflict
	}
}

func (c *TenantSandboxClone) applyDomainMaskLocked(job *CloneJob, domainStatus *DomainStatus) error {
	records := c.snapshots[job.CloneID][domainStatus.Domain]
	if records == nil {
		return ErrStateConflict
	}

	missingFields := c.missingRuleFields(domainStatus.Domain, records)
	if len(missingFields) > 0 {
		domainStatus.State = DomainStateBlocked
		domainStatus.Records = len(records)
		domainStatus.MaskedFields = 0
		domainStatus.UnregisteredFields = missingFields
		return ErrUnregisteredField
	}

	sensitiveFields := make(map[string]struct{})
	projection := make(map[string]map[string]string, len(records))
	for _, record := range records {
		values := make(map[string]string, len(record.Values))
		for field, value := range record.Values {
			if c.rules[domainStatus.Domain][field] {
				sensitiveFields[field] = struct{}{}
				values[field] = MaskedValue
			} else {
				values[field] = value
			}
		}
		projection[record.RecordID] = values
	}

	if c.projections[job.CloneID] == nil {
		c.projections[job.CloneID] = make(map[string]map[string]map[string]string)
	}
	c.projections[job.CloneID][domainStatus.Domain] = projection

	domainStatus.State = DomainStateMasked
	domainStatus.Records = len(records)
	domainStatus.MaskedFields = len(sensitiveFields)
	domainStatus.UnregisteredFields = nil
	return nil
}

func (c *TenantSandboxClone) verifyDomainCoverageLocked(job *CloneJob, domainStatus *DomainStatus) error {
	records := c.snapshots[job.CloneID][domainStatus.Domain]
	projection := c.projections[job.CloneID][domainStatus.Domain]
	if records == nil || projection == nil {
		return ErrMaskCoverage
	}

	for _, record := range records {
		projectedValues, exists := projection[record.RecordID]
		if !exists {
			return ErrMaskCoverage
		}
		for field, originalValue := range record.Values {
			sensitive, registered := c.rules[domainStatus.Domain][field]
			if !registered {
				return ErrUnregisteredField
			}
			actualValue := projectedValues[field]
			if sensitive {
				if actualValue != MaskedValue {
					return ErrMaskCoverage
				}
			} else if actualValue != originalValue {
				return ErrMaskCoverage
			}
		}
	}
	return nil
}

// MaskDomain masks one data domain of a clone.
func (c *TenantSandboxClone) MaskDomain(cloneID, domain string) (DomainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return DomainStatus{}, ErrCloneNotFound
	}
	if job.State != CloneStateMasking {
		return DomainStatus{}, ErrStateConflict
	}

	domainStatus := findDomainStatus(job, domain)
	if domainStatus == nil {
		return DomainStatus{}, ErrDomainNotFound
	}
	if domainStatus.State == DomainStateVerified {
		return domainStatusView(domainStatus), ErrStateConflict
	}

	if err := c.applyDomainMaskLocked(job, domainStatus); err != nil {
		c.rebuildBlockedFields(job)
		return domainStatusView(domainStatus), err
	}
	c.rebuildBlockedFields(job)
	return domainStatusView(domainStatus), nil
}

// VerifyMasking checks the masking coverage of one data domain.
func (c *TenantSandboxClone) VerifyMasking(cloneID, domain string) (DomainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return DomainStatus{}, ErrCloneNotFound
	}
	if job.State != CloneStateMasking {
		return DomainStatus{}, ErrStateConflict
	}

	domainStatus := findDomainStatus(job, domain)
	if domainStatus == nil {
		return DomainStatus{}, ErrDomainNotFound
	}

	switch domainStatus.State {
	case DomainStateBlocked:
		return domainStatusView(domainStatus), ErrDomainBlocked
	case DomainStateVerified:
		return domainStatusView(domainStatus), ErrStateConflict
	case DomainStateMasked:
		if err := c.verifyDomainCoverageLocked(job, domainStatus); err != nil {
			return domainStatusView(domainStatus), err
		}
		domainStatus.State = DomainStateVerified
		return domainStatusView(domainStatus), nil
	default:
		return domainStatusView(domainStatus), ErrStateConflict
	}
}

// ProvisionSandbox creates the sandbox tenant of a clone.
func (c *TenantSandboxClone) ProvisionSandbox(cloneID, sandboxTenantID string) (SandboxTenant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return SandboxTenant{}, ErrCloneNotFound
	}
	if blankIdentifier(sandboxTenantID) {
		return SandboxTenant{}, ErrInvalidTenantID
	}
	if job.State != CloneStateMasking {
		return SandboxTenant{}, ErrStateConflict
	}
	for i := range job.Domains {
		if job.Domains[i].State != DomainStateVerified {
			return SandboxTenant{}, ErrDomainsPending
		}
	}
	if c.activeSandboxCount(job.SourceTenantID) >= c.cfg.MaxActiveSandboxesPerSource {
		return SandboxTenant{}, ErrSandboxQuota
	}

	sandbox := &SandboxTenant{
		CloneID:         cloneID,
		SandboxTenantID: sandboxTenantID,
		State:           SandboxStateProvisioning,
	}
	c.sandboxes[cloneID] = sandbox
	if c.members[cloneID] == nil {
		c.members[cloneID] = make([]*SandboxMember, 0)
	}
	if c.bindings[cloneID] == nil {
		c.bindings[cloneID] = make([]*IntegrationBinding, 0)
	}

	job.State = CloneStateProvisioning
	job.SandboxTenantID = sandboxTenantID
	return *sandbox, nil
}

// MarkReady publishes the sandbox after a fresh coverage check.
func (c *TenantSandboxClone) MarkReady(cloneID string) (SandboxTenant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return SandboxTenant{}, ErrCloneNotFound
	}
	sandbox, exists := c.sandboxes[cloneID]
	if !exists {
		return SandboxTenant{}, ErrSandboxNotFound
	}
	if job.State != CloneStateProvisioning || sandbox.State != SandboxStateProvisioning {
		return SandboxTenant{}, ErrStateConflict
	}

	for i := range job.Domains {
		domainStatus := &job.Domains[i]

		if err := c.applyDomainMaskLocked(job, domainStatus); err != nil {
			c.rebuildBlockedFields(job)
			return SandboxTenant{}, err
		}
		if err := c.verifyDomainCoverageLocked(job, domainStatus); err != nil {
			c.rebuildBlockedFields(job)
			return SandboxTenant{}, err
		}

		liveMissingFields := c.missingRuleFields(domainStatus.Domain, c.source[job.SourceTenantID][domainStatus.Domain])
		if len(liveMissingFields) > 0 {
			domainStatus.State = DomainStateBlocked
			domainStatus.UnregisteredFields = liveMissingFields
			c.rebuildBlockedFields(job)
			return SandboxTenant{}, fmt.Errorf("%w: %s", ErrUnregisteredField, strings.Join(liveMissingFields, ", "))
		}

		domainStatus.State = DomainStateVerified
		domainStatus.UnregisteredFields = nil
	}

	sandbox.State = SandboxStateReady
	sandbox.ExpiresAt = c.now.Add(job.TTL)
	job.State = CloneStateReady
	return *sandbox, nil
}

// ReadSandboxField reads one masked field value from the sandbox projection.
func (c *TenantSandboxClone) ReadSandboxField(cloneID, domain, recordID, field string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return "", false
	}
	domainStatus := findDomainStatus(job, domain)
	if domainStatus == nil {
		return "", false
	}
	if domainStatus.State != DomainStateMasked && domainStatus.State != DomainStateVerified {
		return "", false
	}

	recordValues, exists := c.projections[cloneID][domain][recordID]
	if !exists {
		return "", false
	}
	value, exists := recordValues[field]
	if !exists {
		return "", false
	}
	if c.rules[domain][field] {
		return MaskedValue, true
	}
	return value, true
}

func sandboxMemberAllowed(sandbox *SandboxTenant) bool {
	return sandbox != nil && (sandbox.State == SandboxStateProvisioning || sandbox.State == SandboxStateReady)
}

func normalizeMemberEmail(email, sandboxDomain string) (string, error) {
	address := strings.TrimSpace(email)
	at := strings.IndexByte(address, '@')
	if address == "" || at <= 0 || at == len(address)-1 {
		return "", ErrInvalidEmail
	}
	localPart := address[:at]
	if strings.ContainsAny(localPart, " \t\r\n") || strings.ContainsAny(address[at+1:], " \t\r\n") {
		return "", ErrInvalidEmail
	}
	return localPart + "@" + strings.TrimSpace(sandboxDomain), nil
}

// RegisterMember adds one member to a provisioned sandbox.
func (c *TenantSandboxClone) RegisterMember(cloneID, email string) (SandboxMember, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sandbox, exists := c.sandboxes[cloneID]
	if !exists || !sandboxMemberAllowed(sandbox) {
		return SandboxMember{}, ErrSandboxNotReady
	}

	sandboxEmail, err := normalizeMemberEmail(email, c.cfg.SandboxEmailDomain)
	if err != nil {
		return SandboxMember{}, err
	}
	for _, member := range c.members[cloneID] {
		if member.Email == sandboxEmail {
			return SandboxMember{}, ErrMemberExists
		}
	}

	c.memberSequences[cloneID]++
	member := &SandboxMember{
		CloneID:  cloneID,
		MemberID: fmt.Sprintf("member-%d", c.memberSequences[cloneID]),
		Email:    sandboxEmail,
	}
	c.members[cloneID] = append(c.members[cloneID], member)
	sandbox.MemberCount = len(c.members[cloneID])
	return *member, nil
}

func isolatedIntegrationTarget(targetURL, isolatedHost string) bool {
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Host == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	expected := strings.ToLower(strings.TrimSpace(isolatedHost))
	if expected == "" {
		return false
	}
	return host == expected || strings.HasSuffix(host, "."+expected)
}

// RegisterIntegration records one external integration of a sandbox.
func (c *TenantSandboxClone) RegisterIntegration(cloneID, name, targetURL string) (IntegrationBinding, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sandbox, exists := c.sandboxes[cloneID]
	if !exists || !sandboxMemberAllowed(sandbox) {
		return IntegrationBinding{}, ErrSandboxNotReady
	}
	if blankIdentifier(name) || blankIdentifier(targetURL) {
		return IntegrationBinding{}, ErrInvalidIntegration
	}

	normalizedURL := strings.TrimSpace(targetURL)
	parsed, err := url.Parse(normalizedURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return IntegrationBinding{}, ErrInvalidIntegration
	}

	binding := &IntegrationBinding{
		CloneID:   cloneID,
		Name:      name,
		TargetURL: normalizedURL,
		Isolated:  isolatedIntegrationTarget(normalizedURL, c.cfg.IsolatedIntegrationHost),
	}

	bindings := c.bindings[cloneID]
	for i, existing := range bindings {
		if existing.Name == name {
			bindings[i] = binding
			c.bindings[cloneID] = bindings
			sandbox.IntegrationCount = len(bindings)
			return *binding, nil
		}
	}

	c.bindings[cloneID] = append(bindings, binding)
	sandbox.IntegrationCount = len(c.bindings[cloneID])
	return *binding, nil
}

// ResolveIntegration resolves one sandbox integration to its isolated target.
func (c *TenantSandboxClone) ResolveIntegration(cloneID, name string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, binding := range c.bindings[cloneID] {
		if binding.Name != name {
			continue
		}
		if !binding.Isolated {
			return "", ErrProductionIntegration
		}
		return binding.TargetURL, nil
	}
	return "", ErrIntegrationNotFound
}

// RenewSandbox extends the retention of a ready sandbox.
func (c *TenantSandboxClone) RenewSandbox(cloneID string, ttl time.Duration) (SandboxTenant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sandbox, exists := c.sandboxes[cloneID]
	if !exists {
		return SandboxTenant{}, ErrSandboxNotFound
	}
	if sandbox.State != SandboxStateReady {
		return SandboxTenant{}, ErrStateConflict
	}
	if !c.ttlAllowed(ttl) {
		return SandboxTenant{}, ErrInvalidTTL
	}

	sandbox.ExpiresAt = c.now.Add(ttl)
	if job := c.clones[cloneID]; job != nil {
		job.TTL = ttl
	}
	return *sandbox, nil
}

// ReclaimSandbox releases one sandbox without touching the source tenant.
func (c *TenantSandboxClone) ReclaimSandbox(cloneID, reason string) (SandboxTenant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sandbox, exists := c.sandboxes[cloneID]
	if !exists {
		return SandboxTenant{}, ErrSandboxNotFound
	}
	if sandbox.State == SandboxStateReclaimed {
		return SandboxTenant{}, ErrStateConflict
	}

	sandbox.State = SandboxStateReclaimed
	sandbox.ReclaimedReason = reason
	sandbox.MemberCount = 0
	c.members[cloneID] = nil
	if job := c.clones[cloneID]; job != nil {
		job.State = CloneStateReclaimed
	}
	return *sandbox, nil
}

// ExpireSandboxes reclaims every sandbox whose retention has ended.
func (c *TenantSandboxClone) ExpireSandboxes(now time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	expiredCount := 0
	for cloneID, sandbox := range c.sandboxes {
		if sandbox.State != SandboxStateReady || sandbox.ExpiresAt.IsZero() || sandbox.ExpiresAt.After(now) {
			continue
		}
		sandbox.State = SandboxStateExpired
		if job := c.clones[cloneID]; job != nil && job.State == CloneStateReady {
			job.State = CloneStateExpired
		}
		expiredCount++
	}
	return expiredCount
}

// CloneState returns one clone job record.
func (c *TenantSandboxClone) CloneState(cloneID string) (CloneJob, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return CloneJob{}, false
	}
	return cloneJobView(job), true
}

// SandboxState returns the sandbox of one clone.
func (c *TenantSandboxClone) SandboxState(cloneID string) (SandboxTenant, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sandbox, exists := c.sandboxes[cloneID]
	if !exists {
		return SandboxTenant{}, false
	}
	return *sandbox, true
}

// SourceRecordCount counts the records loaded for one source data domain.
func (c *TenantSandboxClone) SourceRecordCount(tenantID, domain string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.source[tenantID][domain])
}

// RetireSourceTenant marks a production tenant as retired.
func (c *TenantSandboxClone) RetireSourceTenant(tenantID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if blankIdentifier(tenantID) {
		return ErrInvalidTenantID
	}
	c.retired[tenantID] = true
	return nil
}

// AbortClone stops a clone before it reaches ready.
func (c *TenantSandboxClone) AbortClone(cloneID, reason string) (CloneJob, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	job, exists := c.clones[cloneID]
	if !exists {
		return CloneJob{}, ErrCloneNotFound
	}

	switch job.State {
	case CloneStateRequested, CloneStateSnapshotting, CloneStateMasking, CloneStateProvisioning:
		job.State = CloneStateAborted
		job.Reason = reason
		if sandbox := c.sandboxes[cloneID]; sandbox != nil && sandbox.State != SandboxStateReclaimed {
			sandbox.State = SandboxStateReclaimed
			sandbox.ReclaimedReason = reason
			sandbox.MemberCount = 0
			c.members[cloneID] = nil
		}
		return cloneJobView(job), nil
	default:
		return CloneJob{}, ErrStateConflict
	}
}

// Snapshot serialises the pipeline for recovery.
func (c *TenantSandboxClone) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := persistedSnapshot{
		Version:         snapshotVersion,
		Now:             c.now,
		Config:          c.cfg,
		Rules:           c.rules,
		Source:          c.source,
		Retired:         c.retired,
		Clones:          make([]CloneJob, 0, len(c.clones)),
		Sandboxes:       make([]SandboxTenant, 0, len(c.sandboxes)),
		Members:         make(map[string][]SandboxMember, len(c.members)),
		Bindings:        make(map[string][]IntegrationBinding, len(c.bindings)),
		Snapshots:       c.snapshots,
		Projections:     c.projections,
		MemberSequences: c.memberSequences,
	}

	for _, job := range c.clones {
		snapshot.Clones = append(snapshot.Clones, cloneJobView(job))
	}
	for _, sandbox := range c.sandboxes {
		snapshot.Sandboxes = append(snapshot.Sandboxes, *sandbox)
	}
	for cloneID, members := range c.members {
		copiedMembers := make([]SandboxMember, 0, len(members))
		for _, member := range members {
			copiedMembers = append(copiedMembers, *member)
		}
		snapshot.Members[cloneID] = copiedMembers
	}
	for cloneID, bindings := range c.bindings {
		copiedBindings := make([]IntegrationBinding, 0, len(bindings))
		for _, binding := range bindings {
			copiedBindings = append(copiedBindings, *binding)
		}
		snapshot.Bindings[cloneID] = copiedBindings
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the pipeline content with a snapshot payload.
func (c *TenantSandboxClone) Restore(data []byte) error {
	var snapshot persistedSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version", ErrBadSnapshot)
	}
	for _, job := range snapshot.Clones {
		if job.CloneID == "" || job.SourceTenantID == "" || len(job.Domains) == 0 {
			return fmt.Errorf("%w: invalid clone record", ErrBadSnapshot)
		}
	}
	for _, sandbox := range snapshot.Sandboxes {
		if sandbox.CloneID == "" || sandbox.SandboxTenantID == "" {
			return fmt.Errorf("%w: invalid sandbox record", ErrBadSnapshot)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = snapshot.Now
	c.cfg = snapshot.Config
	c.rules = snapshot.Rules
	if c.rules == nil {
		c.rules = make(map[string]map[string]bool)
	}
	c.source = snapshot.Source
	if c.source == nil {
		c.source = make(map[string]map[string][]SourceRecord)
	}
	c.retired = snapshot.Retired
	if c.retired == nil {
		c.retired = make(map[string]bool)
	}

	c.clones = make(map[string]*CloneJob, len(snapshot.Clones))
	for i := range snapshot.Clones {
		job := snapshot.Clones[i]
		c.clones[job.CloneID] = &job
	}

	c.sandboxes = make(map[string]*SandboxTenant, len(snapshot.Sandboxes))
	for i := range snapshot.Sandboxes {
		sandbox := snapshot.Sandboxes[i]
		c.sandboxes[sandbox.CloneID] = &sandbox
	}

	c.members = make(map[string][]*SandboxMember, len(snapshot.Members))
	for cloneID, members := range snapshot.Members {
		copiedMembers := make([]*SandboxMember, len(members))
		for i := range members {
			member := members[i]
			copiedMembers[i] = &member
		}
		c.members[cloneID] = copiedMembers
	}

	c.bindings = make(map[string][]*IntegrationBinding, len(snapshot.Bindings))
	for cloneID, bindings := range snapshot.Bindings {
		copiedBindings := make([]*IntegrationBinding, len(bindings))
		for i := range bindings {
			binding := bindings[i]
			copiedBindings[i] = &binding
		}
		c.bindings[cloneID] = copiedBindings
	}

	c.snapshots = snapshot.Snapshots
	if c.snapshots == nil {
		c.snapshots = make(map[string]map[string][]SourceRecord)
	}
	c.projections = snapshot.Projections
	if c.projections == nil {
		c.projections = make(map[string]map[string]map[string]map[string]string)
	}
	c.memberSequences = snapshot.MemberSequences
	if c.memberSequences == nil {
		c.memberSequences = make(map[string]int)
	}
	return nil
}
