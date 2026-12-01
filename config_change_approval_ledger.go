package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey       = errors.New("invalid config key")
	ErrInvalidValue     = errors.New("invalid candidate value")
	ErrInvalidSubmitter = errors.New("invalid submitter")
	ErrApprovalNotFound = errors.New("change approval not found")
	ErrNotSubmitter     = errors.New("only the submitter may edit the draft")
	ErrStateConflict    = errors.New("change approval state conflict")
	ErrSelfApproval     = errors.New("submitter cannot approve the same change")
	ErrPendingLimit     = errors.New("pending approval limit reached")
	ErrBaselineDrift    = errors.New("baseline revision moved since approval")
	ErrCandidateDrift   = errors.New("candidate value moved since approval")
	ErrApprovalExpired  = errors.New("change approval expired")
	ErrBadSnapshot      = errors.New("malformed approval ledger snapshot")
)

// Change approval states.
const (
	ApprovalDraft       = "draft"
	ApprovalPending     = "pending"
	ApprovalApproved    = "approved"
	ApprovalApplied     = "applied"
	ApprovalRejected    = "rejected"
	ApprovalInvalidated = "invalidated"
	ApprovalExpired     = "expired"
)

const (
	defaultApprovalTTL      = 72 * time.Hour
	defaultMaxPendingPerKey = 5
	snapshotFormatVersion   = 1
	approvalIDPrefix        = "cca-"
)

// ApprovalConfig bounds one approval ledger.
type ApprovalConfig struct {
	ApprovalTTL      time.Duration
	MaxPendingPerKey int
}

// ChangeApproval is one configuration change request.
type ChangeApproval struct {
	ApprovalID      string
	Key             string
	Candidate       string
	CandidateDigest string
	Submitter       string
	Approver        string
	BaseRevision    int
	FrozenDigest    string
	FrozenRevision  int
	State           string
	Reason          string
	CreatedAt       time.Time
	ApprovedAt      time.Time
	ExpiresAt       time.Time
	AppliedAt       time.Time
	AppliedRevision int
}

// ApplyResult is the single outcome of applying one approval.
type ApplyResult struct {
	ApprovalID string
	Key        string
	Value      string
	Revision   int
	State      string
	Duplicate  bool
	AppliedAt  time.Time
}

// ledgerSnapshot is the on-disk/exported shape of the whole ledger.
type ledgerSnapshot struct {
	FormatVersion int               `json:"format_version"`
	Now           time.Time         `json:"now"`
	NextSeq       int64             `json:"next_seq"`
	Order         []string          `json:"order"`
	Approvals     []ChangeApproval  `json:"approvals"`
	Values        map[string]string `json:"values"`
	Revisions     map[string]int    `json:"revisions"`
}

// ConfigChangeApprovalLedger owns change approvals, frozen baselines and revisions.
type ConfigChangeApprovalLedger struct {
	mu sync.Mutex

	cfg ApprovalConfig

	now      time.Time
	clockSet bool

	approvals map[string]*ChangeApproval
	order     []string
	values    map[string]string
	revisions map[string]int
	nextSeq   int64
}

// NewConfigChangeApprovalLedger builds an empty approval ledger.
func NewConfigChangeApprovalLedger(cfg ApprovalConfig) *ConfigChangeApprovalLedger {
	if cfg.ApprovalTTL <= 0 {
		cfg.ApprovalTTL = defaultApprovalTTL
	}
	if cfg.MaxPendingPerKey <= 0 {
		cfg.MaxPendingPerKey = defaultMaxPendingPerKey
	}
	return &ConfigChangeApprovalLedger{
		cfg:       cfg,
		approvals: make(map[string]*ChangeApproval),
		values:    make(map[string]string),
		revisions: make(map[string]int),
	}
}

// Config returns the TTL and pending caps the ledger was built with.
func (c *ConfigChangeApprovalLedger) Config() ApprovalConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetNow moves the clock used for approval expiry.
func (c *ConfigChangeApprovalLedger) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
	c.clockSet = true
}

// clockNowLocked returns the injected clock or the wall clock when unset.
// The caller must hold c.mu.
func (c *ConfigChangeApprovalLedger) clockNowLocked() time.Time {
	if c.clockSet {
		return c.now
	}
	return time.Now()
}

// digestCandidate summarises the exact candidate value that will be written.
func digestCandidate(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// newApprovalIDLocked allocates a unique approval id. The caller must hold c.mu.
func (c *ConfigChangeApprovalLedger) newApprovalIDLocked() string {
	for {
		c.nextSeq++
		id := fmt.Sprintf("%s%d", approvalIDPrefix, c.nextSeq)
		if _, exists := c.approvals[id]; !exists {
			return id
		}
	}
}

// SubmitDraft registers a new draft change for a key.
func (c *ConfigChangeApprovalLedger) SubmitDraft(key, value, submitter string) (ChangeApproval, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return ChangeApproval{}, ErrInvalidKey
	}
	if strings.TrimSpace(value) == "" {
		return ChangeApproval{}, ErrInvalidValue
	}
	if strings.TrimSpace(submitter) == "" {
		return ChangeApproval{}, ErrInvalidSubmitter
	}

	record := &ChangeApproval{
		ApprovalID:      c.newApprovalIDLocked(),
		Key:             key,
		Candidate:       value,
		CandidateDigest: digestCandidate(value),
		Submitter:       submitter,
		State:           ApprovalDraft,
		BaseRevision:    c.revisions[key],
		CreatedAt:       c.clockNowLocked(),
	}
	c.approvals[record.ApprovalID] = record
	c.order = append(c.order, record.ApprovalID)
	return *record, nil
}

// EditDraft replaces the candidate value of a draft.
func (c *ConfigChangeApprovalLedger) EditDraft(approvalID, value, actor string) (ChangeApproval, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.approvals[approvalID]
	if !ok {
		return ChangeApproval{}, ErrApprovalNotFound
	}
	if record.State != ApprovalDraft {
		return ChangeApproval{}, ErrStateConflict
	}
	if actor != record.Submitter {
		return ChangeApproval{}, ErrNotSubmitter
	}
	if strings.TrimSpace(value) == "" {
		return ChangeApproval{}, ErrInvalidValue
	}

	record.Candidate = value
	record.CandidateDigest = digestCandidate(value)
	return *record, nil
}

// SubmitForApproval moves a draft into the pending queue.
func (c *ConfigChangeApprovalLedger) SubmitForApproval(approvalID string) (ChangeApproval, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.approvals[approvalID]
	if !ok {
		return ChangeApproval{}, ErrApprovalNotFound
	}
	if record.State != ApprovalDraft {
		return ChangeApproval{}, ErrStateConflict
	}

	pending := 0
	for _, id := range c.order {
		other := c.approvals[id]
		if other.Key == record.Key && other.State == ApprovalPending {
			pending++
		}
	}
	if pending >= c.cfg.MaxPendingPerKey {
		return ChangeApproval{}, ErrPendingLimit
	}

	record.State = ApprovalPending
	return *record, nil
}

// Approve freezes the candidate digest and baseline revision.
func (c *ConfigChangeApprovalLedger) Approve(approvalID, approver string) (ChangeApproval, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.approvals[approvalID]
	if !ok {
		return ChangeApproval{}, ErrApprovalNotFound
	}
	if record.State != ApprovalPending {
		return ChangeApproval{}, ErrStateConflict
	}
	if approver == record.Submitter {
		return ChangeApproval{}, ErrSelfApproval
	}

	now := c.clockNowLocked()
	// Freeze candidate summary and the baseline revision this change was
	// authored against in the same critical-section write as the state move.
	record.State = ApprovalApproved
	record.Approver = approver
	record.ApprovedAt = now
	record.ExpiresAt = now.Add(c.cfg.ApprovalTTL)
	record.FrozenDigest = record.CandidateDigest
	record.FrozenRevision = record.BaseRevision
	return *record, nil
}

// Reject closes a pending change without applying it.
func (c *ConfigChangeApprovalLedger) Reject(approvalID, approver, reason string) (ChangeApproval, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.approvals[approvalID]
	if !ok {
		return ChangeApproval{}, ErrApprovalNotFound
	}
	if record.State != ApprovalPending {
		return ChangeApproval{}, ErrStateConflict
	}
	if approver == record.Submitter {
		return ChangeApproval{}, ErrSelfApproval
	}

	record.State = ApprovalRejected
	record.Approver = approver
	record.Reason = reason
	return *record, nil
}

// Apply commits an approved change if the frozen candidate and baseline still
// match. Comparison and the write happen inside one critical section.
func (c *ConfigChangeApprovalLedger) Apply(approvalID string) (ApplyResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.approvals[approvalID]
	if !ok {
		return ApplyResult{}, ErrApprovalNotFound
	}

	// A successfully applied approval is applied exactly once: repeat clicks
	// replay the first outcome and never bump the revision again.
	if record.State == ApprovalApplied {
		return ApplyResult{
			ApprovalID: record.ApprovalID,
			Key:        record.Key,
			Value:      record.Candidate,
			Revision:   record.AppliedRevision,
			State:      ApprovalApplied,
			Duplicate:  true,
			AppliedAt:  record.AppliedAt,
		}, nil
	}
	if record.State == ApprovalExpired {
		return ApplyResult{}, ErrApprovalExpired
	}
	if record.State != ApprovalApproved {
		return ApplyResult{}, ErrStateConflict
	}

	now := c.clockNowLocked()
	if !record.ExpiresAt.IsZero() && !now.Before(record.ExpiresAt) {
		record.State = ApprovalExpired
		return ApplyResult{}, ErrApprovalExpired
	}

	// Candidate summary is checked first: the approved bytes must be the same
	// bytes the approver signed off on.
	if digestCandidate(record.Candidate) != record.FrozenDigest {
		record.State = ApprovalInvalidated
		record.Reason = "candidate digest drift: candidate changed after approval"
		return ApplyResult{}, ErrCandidateDrift
	}

	// Then the baseline revision. Content may have been restored to its original
	// text, but a revision that moved means the baseline is no longer the one
	// frozen at approval time.
	currentRevision := c.revisions[record.Key]
	if currentRevision != record.FrozenRevision {
		record.State = ApprovalInvalidated
		record.Reason = fmt.Sprintf("baseline revision drift: frozen %d, current %d", record.FrozenRevision, currentRevision)
		return ApplyResult{}, ErrBaselineDrift
	}

	// Whole-value write only: no three-way merge and no concatenation with the
	// current value. The per-key revision is monotonic and starts at one.
	newRevision := currentRevision + 1
	c.revisions[record.Key] = newRevision
	c.values[record.Key] = record.Candidate

	record.State = ApprovalApplied
	record.AppliedAt = now
	record.AppliedRevision = newRevision

	return ApplyResult{
		ApprovalID: record.ApprovalID,
		Key:        record.Key,
		Value:      record.Candidate,
		Revision:   newRevision,
		State:      ApprovalApplied,
		Duplicate:  false,
		AppliedAt:  now,
	}, nil
}

// GetApproval returns one change approval.
func (c *ConfigChangeApprovalLedger) GetApproval(approvalID string) (ChangeApproval, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.approvals[approvalID]
	if !ok {
		return ChangeApproval{}, false
	}
	return *record, true
}

// ListPending lists the pending approvals of a key in submission order.
func (c *ConfigChangeApprovalLedger) ListPending(key string) []ChangeApproval {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending := make([]ChangeApproval, 0)
	for _, id := range c.order {
		record := c.approvals[id]
		if record.Key == key && record.State == ApprovalPending {
			pending = append(pending, *record)
		}
	}
	return pending
}

// CurrentRevision returns the committed revision of a key.
func (c *ConfigChangeApprovalLedger) CurrentRevision(key string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revisions[key], nil
}

// CurrentValue returns the committed value of a key.
func (c *ConfigChangeApprovalLedger) CurrentValue(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.values[key]
	return value, ok
}

// ExpireApprovals marks approved changes whose absolute deadline has passed as
// expired and returns how many were transitioned. Expired records are never
// touched again.
func (c *ConfigChangeApprovalLedger) ExpireApprovals(now time.Time) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	expired := 0
	for _, id := range c.order {
		record := c.approvals[id]
		if record.State != ApprovalApproved || record.ExpiresAt.IsZero() {
			continue
		}
		if !now.Before(record.ExpiresAt) {
			record.State = ApprovalExpired
			expired++
		}
	}
	return expired, nil
}

// Snapshot serializes approvals, frozen summaries, baseline revisions and the
// current committed values/revisions as one consistent payload.
func (c *ConfigChangeApprovalLedger) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := ledgerSnapshot{
		FormatVersion: snapshotFormatVersion,
		Now:           c.clockNowLocked(),
		NextSeq:       c.nextSeq,
		Order:         append([]string(nil), c.order...),
		Approvals:     make([]ChangeApproval, 0, len(c.order)),
		Values:        make(map[string]string, len(c.values)),
		Revisions:     make(map[string]int, len(c.revisions)),
	}
	for key, value := range c.values {
		snapshot.Values[key] = value
	}
	for key, revision := range c.revisions {
		snapshot.Revisions[key] = revision
	}
	for _, id := range c.order {
		snapshot.Approvals = append(snapshot.Approvals, *c.approvals[id])
	}
	return json.Marshal(snapshot)
}

// Restore replaces the ledger with a validated snapshot. Parsing and all
// validation complete before any live state is touched, so a bad payload
// leaves the existing account intact.
func (c *ConfigChangeApprovalLedger) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot ledgerSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.FormatVersion != snapshotFormatVersion || snapshot.NextSeq < 0 {
		return ErrBadSnapshot
	}

	records := make(map[string]*ChangeApproval, len(snapshot.Approvals))
	for index := range snapshot.Approvals {
		approval := snapshot.Approvals[index]
		if strings.TrimSpace(approval.ApprovalID) == "" || strings.TrimSpace(approval.Key) == "" {
			return ErrBadSnapshot
		}
		if _, exists := records[approval.ApprovalID]; exists {
			return ErrBadSnapshot
		}
		if !validApprovalState(approval.State) || approval.CandidateDigest == "" {
			return ErrBadSnapshot
		}
		switch approval.State {
		case ApprovalApproved, ApprovalApplied, ApprovalExpired, ApprovalInvalidated:
			if approval.FrozenDigest == "" || approval.FrozenRevision < 0 ||
				approval.ApprovedAt.IsZero() || approval.ExpiresAt.IsZero() ||
				approval.Approver == "" {
				return ErrBadSnapshot
			}
		}
		if approval.State == ApprovalApplied {
			if approval.AppliedRevision <= 0 || approval.AppliedAt.IsZero() {
				return ErrBadSnapshot
			}
		}
		record := approval
		records[approval.ApprovalID] = &record
	}

	order := make([]string, 0, len(snapshot.Order)+len(snapshot.Approvals))
	if len(snapshot.Order) > 0 {
		seen := make(map[string]struct{}, len(snapshot.Order))
		for _, id := range snapshot.Order {
			if _, ok := records[id]; !ok {
				return ErrBadSnapshot
			}
			if _, dup := seen[id]; dup {
				return ErrBadSnapshot
			}
			seen[id] = struct{}{}
			order = append(order, id)
		}
		if len(seen) != len(records) {
			return ErrBadSnapshot
		}
	} else {
		for index := range snapshot.Approvals {
			order = append(order, snapshot.Approvals[index].ApprovalID)
		}
	}

	values := make(map[string]string, len(snapshot.Values))
	for key, value := range snapshot.Values {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
			return ErrBadSnapshot
		}
		values[key] = value
	}

	revisions := make(map[string]int, len(snapshot.Revisions))
	for key, revision := range snapshot.Revisions {
		if strings.TrimSpace(key) == "" || revision <= 0 {
			return ErrBadSnapshot
		}
		revisions[key] = revision
	}

	// The committed maps must agree with the applied approvals: the highest
	// applied revision per key is the current revision and its candidate is
	// the current value.
	latestRevision := make(map[string]int)
	latestCandidate := make(map[string]string)
	for _, approval := range snapshot.Approvals {
		if approval.State != ApprovalApplied {
			continue
		}
		if prior, ok := latestRevision[approval.Key]; ok {
			if approval.AppliedRevision == prior {
				return ErrBadSnapshot
			}
			if approval.AppliedRevision > prior {
				latestRevision[approval.Key] = approval.AppliedRevision
				latestCandidate[approval.Key] = approval.Candidate
			}
		} else {
			latestRevision[approval.Key] = approval.AppliedRevision
			latestCandidate[approval.Key] = approval.Candidate
		}
	}
	for key, revision := range latestRevision {
		if current, ok := revisions[key]; !ok || current != revision {
			return ErrBadSnapshot
		}
		if values[key] != latestCandidate[key] {
			return ErrBadSnapshot
		}
	}
	for key := range revisions {
		if _, ok := latestRevision[key]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := values[key]; !ok {
			return ErrBadSnapshot
		}
	}
	for key := range values {
		if _, ok := revisions[key]; !ok {
			return ErrBadSnapshot
		}
	}

	// Terminal applied/invalidated history must never roll backwards when a
	// snapshot is restored into a live ledger.
	for id, current := range c.approvals {
		incoming, ok := records[id]
		switch current.State {
		case ApprovalApplied:
			if !ok || incoming.State != ApprovalApplied {
				return ErrBadSnapshot
			}
		case ApprovalInvalidated:
			if !ok || incoming.State != ApprovalInvalidated {
				return ErrBadSnapshot
			}
		}
	}

	c.approvals = records
	c.order = order
	c.values = values
	c.revisions = revisions
	c.nextSeq = snapshot.NextSeq
	if !snapshot.Now.IsZero() {
		c.now = snapshot.Now
		c.clockSet = true
	}
	return nil
}

func validApprovalState(state string) bool {
	switch state {
	case ApprovalDraft, ApprovalPending, ApprovalApproved, ApprovalApplied,
		ApprovalRejected, ApprovalInvalidated, ApprovalExpired:
		return true
	default:
		return false
	}
}
