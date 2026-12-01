package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCaseID       = errors.New("invalid merge case id")
	ErrInvalidProfileID    = errors.New("invalid profile id")
	ErrInvalidRelations    = errors.New("invalid relation count")
	ErrSameProfile         = errors.New("keep profile and merged profile are identical")
	ErrCaseExists          = errors.New("merge case already exists")
	ErrCaseNotFound        = errors.New("merge case not found")
	ErrCaseTerminal        = errors.New("merge case already terminal")
	ErrCaseExpired         = errors.New("merge case expired")
	ErrCaseLimit           = errors.New("open merge case limit reached")
	ErrProfileNotFound     = errors.New("profile not found")
	ErrProfileExists       = errors.New("profile already registered")
	ErrProfileNotActive    = errors.New("profile is not active")
	ErrProfileFrozen       = errors.New("profile frozen by a merge case")
	ErrConsentActor        = errors.New("profile is not a party of the merge case")
	ErrDuplicateConsent    = errors.New("profile already responded")
	ErrConsentWindowClosed = errors.New("merge consent window closed")
	ErrNotBothConfirmed    = errors.New("both profiles must confirm before merge")
	ErrMergeConflict       = errors.New("keep profile changed after the case was opened")
	ErrBadSnapshot         = errors.New("malformed merge snapshot")
)

// Merge case states.
const (
	MergeStateAwaiting  = "awaiting_confirmation"
	MergeStateMergeable = "mergeable"
	MergeStateMerged    = "merged"
	MergeStateRejected  = "rejected"
	MergeStateCancelled = "cancelled"
	MergeStateExpired   = "expired"
)

// Profile states.
const (
	ProfileStateActive = "active"
	ProfileStateFrozen = "frozen"
	ProfileStateMerged = "merged"
)

// Consent states.
const (
	ConsentStateConfirmed = "confirmed"
	ConsentStateDeclined  = "declined"
)

const (
	snapshotFormat  = "coord_customer_merge_consent"
	snapshotVersion = 1
)

// MergeConfig carries the consent window and the open case ceiling.
type MergeConfig struct {
	ConsentWindow time.Duration
	MaxOpenCases  int
}

// Credential is one login credential owned by a customer profile.
type Credential struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind,omitempty"`
	Revoked   bool      `json:"revoked"`
	RevokedAt time.Time `json:"revoked_at,omitempty"`
}

// CustomerProfile is one customer archive that may be frozen by a case.
type CustomerProfile struct {
	ProfileID   string       `json:"profile_id"`
	DisplayName string       `json:"display_name"`
	State       string       `json:"state"`
	Version     int          `json:"version"`
	Relations   int          `json:"relations"`
	Phone       string       `json:"phone,omitempty"`
	Address     string       `json:"address,omitempty"`
	Credentials []Credential `json:"credentials,omitempty"`
}

// CustomerMergeCase freezes two profiles and tracks their confirmations.
type CustomerMergeCase struct {
	CaseID          string    `json:"case_id"`
	KeepProfileID   string    `json:"keep_profile_id"`
	MergedProfileID string    `json:"merged_profile_id"`
	State           string    `json:"state"`
	OpenedAt        time.Time `json:"opened_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	Confirmed       int       `json:"confirmed"`
}

// MergeConsent is one side's answer to a merge case.
type MergeConsent struct {
	CaseID      string    `json:"case_id"`
	ProfileID   string    `json:"profile_id"`
	State       string    `json:"state"`
	Reason      string    `json:"reason,omitempty"`
	RespondedAt time.Time `json:"responded_at"`
}

// MergeReceipt is the single outcome of an executed merge.
type MergeReceipt struct {
	ReceiptID       string    `json:"receipt_id"`
	CaseID          string    `json:"case_id"`
	KeepProfileID   string    `json:"keep_profile_id"`
	MergedProfileID string    `json:"merged_profile_id"`
	RelationsMoved  int       `json:"relations_moved"`
	CreatedAt       time.Time `json:"created_at"`
	Note            string    `json:"note,omitempty"`
}

type profileRecord struct {
	CustomerProfile
	BlockedByCaseID string `json:"blocked_by_case_id"`
}

type caseRecord struct {
	CustomerMergeCase
	Consents              []MergeConsent `json:"consents"`
	KeepVersionAtOpen     int            `json:"keep_version_at_open"`
	MergedVersionAtOpen   int            `json:"merged_version_at_open"`
	KeepRelationsAtOpen   int            `json:"keep_relations_at_open"`
	MergedRelationsAtOpen int            `json:"merged_relations_at_open"`
	TerminalReason        string         `json:"terminal_reason,omitempty"`
	ExpiredAt             time.Time      `json:"expired_at,omitempty"`
}

type snapshotPayload struct {
	Format         string                    `json:"format"`
	Version        int                       `json:"version"`
	ReceiptCounter int                       `json:"receipt_counter"`
	Profiles       map[string]*profileRecord `json:"profiles"`
	Cases          map[string]*caseRecord    `json:"cases"`
	Receipts       map[string]MergeReceipt   `json:"receipts"`
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

var errSnapshotContent = errors.New("invalid merge snapshot content")

// CoordCustomerMergeConsent freezes profiles, collects two confirmations and
// executes an idempotent merge.
type CoordCustomerMergeConsent struct {
	mu             sync.Mutex
	cfg            MergeConfig
	now            time.Time
	profiles       map[string]*profileRecord
	cases          map[string]*caseRecord
	receipts       map[string]MergeReceipt
	receiptCounter int
}

// NewCoordCustomerMergeConsent builds an empty merge coordinator.
func NewCoordCustomerMergeConsent(cfg MergeConfig) *CoordCustomerMergeConsent {
	if cfg.ConsentWindow <= 0 {
		cfg.ConsentWindow = 30 * time.Minute
	}
	if cfg.MaxOpenCases <= 0 {
		cfg.MaxOpenCases = 1000
	}
	return &CoordCustomerMergeConsent{
		cfg:      cfg,
		profiles: make(map[string]*profileRecord),
		cases:    make(map[string]*caseRecord),
		receipts: make(map[string]MergeReceipt),
	}
}

// Config returns the coordinator budgets.
func (c *CoordCustomerMergeConsent) Config() MergeConfig {
	return c.cfg
}

// SetNow moves the coordinator clock.
func (c *CoordCustomerMergeConsent) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// RegisterProfile adds an active customer profile with a relation count.
func (c *CoordCustomerMergeConsent) RegisterProfile(profileID, displayName string, relations int) (CustomerProfile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := strings.TrimSpace(profileID)
	if id == "" {
		return CustomerProfile{}, ErrInvalidProfileID
	}
	if relations < 0 {
		return CustomerProfile{}, ErrInvalidRelations
	}
	if _, exists := c.profiles[id]; exists {
		return CustomerProfile{}, ErrProfileExists
	}

	profile := CustomerProfile{
		ProfileID:   id,
		DisplayName: displayName,
		State:       ProfileStateActive,
		Version:     1,
		Relations:   relations,
	}
	record := &profileRecord{CustomerProfile: profile}
	c.profiles[id] = record
	return cloneProfile(profile), nil
}

// OpenCase freezes both profiles and opens a merge case awaiting two answers.
func (c *CoordCustomerMergeConsent) OpenCase(caseID, keepProfileID, mergedProfileID string) (CustomerMergeCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseID = strings.TrimSpace(caseID)
	keepID := strings.TrimSpace(keepProfileID)
	mergedID := strings.TrimSpace(mergedProfileID)

	if caseID == "" {
		return CustomerMergeCase{}, ErrInvalidCaseID
	}
	if keepID == "" || mergedID == "" {
		return CustomerMergeCase{}, ErrInvalidProfileID
	}
	if keepID == mergedID {
		return CustomerMergeCase{}, ErrSameProfile
	}
	if _, exists := c.cases[caseID]; exists {
		return CustomerMergeCase{}, ErrCaseExists
	}

	keep, keepOK := c.profiles[keepID]
	merged, mergedOK := c.profiles[mergedID]
	if !keepOK || !mergedOK {
		return CustomerMergeCase{}, ErrProfileNotFound
	}
	if keep.State != ProfileStateActive || merged.State != ProfileStateActive {
		return CustomerMergeCase{}, ErrProfileNotActive
	}
	if c.openCaseCountLocked() >= c.cfg.MaxOpenCases {
		return CustomerMergeCase{}, ErrCaseLimit
	}

	now := c.nowLocked()
	caseRecord := &caseRecord{
		CustomerMergeCase: CustomerMergeCase{
			CaseID:          caseID,
			KeepProfileID:   keepID,
			MergedProfileID: mergedID,
			State:           MergeStateAwaiting,
			OpenedAt:        now,
			ExpiresAt:       now.Add(c.cfg.ConsentWindow),
			Confirmed:       0,
		},
		KeepVersionAtOpen:     keep.Version,
		MergedVersionAtOpen:   merged.Version,
		KeepRelationsAtOpen:   keep.Relations,
		MergedRelationsAtOpen: merged.Relations,
	}

	keep.State = ProfileStateFrozen
	keep.BlockedByCaseID = caseID
	merged.State = ProfileStateFrozen
	merged.BlockedByCaseID = caseID
	c.cases[caseID] = caseRecord

	return caseRecord.CustomerMergeCase, nil
}

// Consent records one side's confirmation.
func (c *CoordCustomerMergeConsent) Consent(caseID, profileID string) (MergeConsent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseID = strings.TrimSpace(caseID)
	profileID = strings.TrimSpace(profileID)
	caseRecord, ok := c.cases[caseID]
	if !ok {
		return MergeConsent{}, ErrCaseNotFound
	}
	if isTerminalCaseState(caseRecord.State) {
		return MergeConsent{}, ErrCaseTerminal
	}

	now := c.nowLocked()
	if !now.Before(caseRecord.ExpiresAt) {
		c.expireCaseLocked(caseRecord, now, "consent window closed")
		return MergeConsent{}, ErrConsentWindowClosed
	}
	if profileID != caseRecord.KeepProfileID && profileID != caseRecord.MergedProfileID {
		return MergeConsent{}, ErrConsentActor
	}
	if c.hasAnsweredLocked(caseRecord, profileID) {
		return MergeConsent{}, ErrDuplicateConsent
	}

	answer := MergeConsent{
		CaseID:      caseID,
		ProfileID:   profileID,
		State:       ConsentStateConfirmed,
		RespondedAt: now,
	}
	caseRecord.Consents = append(caseRecord.Consents, answer)
	caseRecord.Confirmed++
	if caseRecord.Confirmed >= 2 {
		caseRecord.State = MergeStateMergeable
	}
	return answer, nil
}

// Decline records one side's refusal and releases both profiles.
func (c *CoordCustomerMergeConsent) Decline(caseID, profileID, reason string) (MergeConsent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseID = strings.TrimSpace(caseID)
	profileID = strings.TrimSpace(profileID)
	caseRecord, ok := c.cases[caseID]
	if !ok {
		return MergeConsent{}, ErrCaseNotFound
	}
	if isTerminalCaseState(caseRecord.State) {
		return MergeConsent{}, ErrCaseTerminal
	}
	if profileID != caseRecord.KeepProfileID && profileID != caseRecord.MergedProfileID {
		return MergeConsent{}, ErrConsentActor
	}

	answer := MergeConsent{
		CaseID:      caseID,
		ProfileID:   profileID,
		State:       ConsentStateDeclined,
		Reason:      reason,
		RespondedAt: c.nowLocked(),
	}
	caseRecord.Consents = append(caseRecord.Consents, answer)
	c.finishCaseLocked(caseRecord, MergeStateRejected, reason)
	return answer, nil
}

// ExecuteMerge merges the two profiles once both sides confirmed.
func (c *CoordCustomerMergeConsent) ExecuteMerge(caseID string) (MergeReceipt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseID = strings.TrimSpace(caseID)
	caseRecord, ok := c.cases[caseID]
	if !ok {
		return MergeReceipt{}, ErrCaseNotFound
	}
	if receipt, exists := c.receipts[caseID]; exists {
		return receipt, nil
	}

	switch caseRecord.State {
	case MergeStateRejected, MergeStateCancelled:
		return MergeReceipt{}, ErrCaseTerminal
	case MergeStateExpired:
		return MergeReceipt{}, ErrCaseExpired
	case MergeStateMerged:
		return MergeReceipt{}, ErrCaseTerminal
	}

	now := c.nowLocked()
	if !now.Before(caseRecord.ExpiresAt) {
		c.expireCaseLocked(caseRecord, now, "consent window expired")
		return MergeReceipt{}, ErrCaseExpired
	}
	if caseRecord.Confirmed != 2 {
		return MergeReceipt{}, ErrNotBothConfirmed
	}

	keep := c.profiles[caseRecord.KeepProfileID]
	merged := c.profiles[caseRecord.MergedProfileID]
	if keep == nil || merged == nil {
		return MergeReceipt{}, ErrProfileNotFound
	}
	if keep.Version != caseRecord.KeepVersionAtOpen {
		return MergeReceipt{}, ErrMergeConflict
	}

	relationsAfterMerge := keep.Relations + merged.Relations
	note := identityMergeNote(keep, merged)

	keep.Relations = relationsAfterMerge
	keep.Version++
	keep.State = ProfileStateActive
	keep.BlockedByCaseID = ""

	merged.Relations = 0
	merged.State = ProfileStateMerged
	merged.BlockedByCaseID = ""
	revokeCredentials(merged.Credentials, now)

	caseRecord.State = MergeStateMerged
	c.receiptCounter++
	receipt := MergeReceipt{
		ReceiptID:       fmt.Sprintf("MR-%06d", c.receiptCounter),
		CaseID:          caseID,
		KeepProfileID:   caseRecord.KeepProfileID,
		MergedProfileID: caseRecord.MergedProfileID,
		RelationsMoved:  relationsAfterMerge,
		CreatedAt:       now,
		Note:            note,
	}
	c.receipts[caseID] = receipt
	return receipt, nil
}

// CancelCase abandons a case before the merge and releases both profiles.
func (c *CoordCustomerMergeConsent) CancelCase(caseID, reason string) (CustomerMergeCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseID = strings.TrimSpace(caseID)
	caseRecord, ok := c.cases[caseID]
	if !ok {
		return CustomerMergeCase{}, ErrCaseNotFound
	}
	if isTerminalCaseState(caseRecord.State) {
		return CustomerMergeCase{}, ErrCaseTerminal
	}

	c.finishCaseLocked(caseRecord, MergeStateCancelled, reason)
	return caseRecord.CustomerMergeCase, nil
}

// WriteProfile reports whether a profile accepts writes; a frozen profile
// returns the blocking case id.
func (c *CoordCustomerMergeConsent) WriteProfile(profileID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := strings.TrimSpace(profileID)
	profile, ok := c.profiles[id]
	if !ok {
		return "", ErrProfileNotFound
	}
	if profile.BlockedByCaseID != "" || profile.State == ProfileStateFrozen {
		return profile.BlockedByCaseID, ErrProfileFrozen
	}
	if profile.State != ProfileStateActive {
		return "", ErrProfileNotActive
	}
	return "", nil
}

// CaseState returns a copy of one merge case.
func (c *CoordCustomerMergeConsent) CaseState(caseID string) (CustomerMergeCase, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseRecord, ok := c.cases[strings.TrimSpace(caseID)]
	if !ok {
		return CustomerMergeCase{}, false
	}
	return caseRecord.CustomerMergeCase, true
}

// ProfileState returns a copy of one profile.
func (c *CoordCustomerMergeConsent) ProfileState(profileID string) (CustomerProfile, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	profile, ok := c.profiles[strings.TrimSpace(profileID)]
	if !ok {
		return CustomerProfile{}, false
	}
	return cloneProfile(profile.CustomerProfile), true
}

// Consents returns the answers of a case in arrival order.
func (c *CoordCustomerMergeConsent) Consents(caseID string) []MergeConsent {
	c.mu.Lock()
	defer c.mu.Unlock()

	caseRecord, ok := c.cases[strings.TrimSpace(caseID)]
	if !ok || len(caseRecord.Consents) == 0 {
		return nil
	}
	return append(make([]MergeConsent, 0, len(caseRecord.Consents)), caseRecord.Consents...)
}

// Receipt returns the merge receipt of a case.
func (c *CoordCustomerMergeConsent) Receipt(caseID string) (MergeReceipt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	receipt, ok := c.receipts[strings.TrimSpace(caseID)]
	if !ok {
		return MergeReceipt{}, false
	}
	return receipt, true
}

// Snapshot serialises the coordinator for recovery.
func (c *CoordCustomerMergeConsent) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Format:         snapshotFormat,
		Version:        snapshotVersion,
		ReceiptCounter: c.receiptCounter,
		Profiles:       c.profiles,
		Cases:          c.cases,
		Receipts:       c.receipts,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payloadBytes)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(checksum[:]),
		Payload:  payloadBytes,
	}
	return json.Marshal(envelope)
}

// Restore replaces the coordinator content with a snapshot payload.
func (c *CoordCustomerMergeConsent) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}

	checksum := sha256.Sum256(envelope.Payload)
	expectedChecksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || subtle.ConstantTimeCompare(expectedChecksum, checksum[:]) != 1 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.profiles = payload.Profiles
	c.cases = payload.Cases
	c.receipts = payload.Receipts
	c.receiptCounter = payload.ReceiptCounter
	return nil
}

func (c *CoordCustomerMergeConsent) nowLocked() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func (c *CoordCustomerMergeConsent) openCaseCountLocked() int {
	count := 0
	for _, caseRecord := range c.cases {
		if !isTerminalCaseState(caseRecord.State) {
			count++
		}
	}
	return count
}

func (c *CoordCustomerMergeConsent) hasAnsweredLocked(caseRecord *caseRecord, profileID string) bool {
	for _, answer := range caseRecord.Consents {
		if answer.ProfileID == profileID {
			return true
		}
	}
	return false
}

func (c *CoordCustomerMergeConsent) finishCaseLocked(caseRecord *caseRecord, state, reason string) {
	caseRecord.State = state
	caseRecord.TerminalReason = reason
	c.releaseCaseFreezeLocked(caseRecord)
}

func (c *CoordCustomerMergeConsent) expireCaseLocked(caseRecord *caseRecord, now time.Time, reason string) {
	caseRecord.State = MergeStateExpired
	caseRecord.ExpiredAt = now
	caseRecord.TerminalReason = reason
	c.releaseCaseFreezeLocked(caseRecord)
}

func (c *CoordCustomerMergeConsent) releaseCaseFreezeLocked(caseRecord *caseRecord) {
	for _, profileID := range []string{caseRecord.KeepProfileID, caseRecord.MergedProfileID} {
		profile, ok := c.profiles[profileID]
		if !ok {
			continue
		}
		profile.State = ProfileStateActive
		profile.BlockedByCaseID = ""
	}
}

func cloneProfile(profile CustomerProfile) CustomerProfile {
	cloned := profile
	if profile.Credentials != nil {
		cloned.Credentials = append(make([]Credential, 0, len(profile.Credentials)), profile.Credentials...)
	}
	return cloned
}

func identityMergeNote(keep, merged *profileRecord) string {
	keepPhone := strings.TrimSpace(keep.Phone)
	mergedPhone := strings.TrimSpace(merged.Phone)
	if keepPhone == "" || keepPhone != mergedPhone || keep.DisplayName == merged.DisplayName {
		return ""
	}
	return fmt.Sprintf("phone match but display name differs: keep=%q merged=%q", keep.DisplayName, merged.DisplayName)
}

func revokeCredentials(credentials []Credential, now time.Time) {
	for index := range credentials {
		credentials[index].Revoked = true
		if credentials[index].RevokedAt.IsZero() {
			credentials[index].RevokedAt = now
		}
	}
}

func isTerminalCaseState(state string) bool {
	switch state {
	case MergeStateMerged, MergeStateRejected, MergeStateCancelled, MergeStateExpired:
		return true
	default:
		return false
	}
}

func hasDeclinedAnswer(caseRecord *caseRecord) bool {
	for _, answer := range caseRecord.Consents {
		if answer.State == ConsentStateDeclined {
			return true
		}
	}
	return false
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload == nil || payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return errSnapshotContent
	}
	if payload.Profiles == nil || payload.Cases == nil || payload.Receipts == nil || payload.ReceiptCounter < 0 {
		return errSnapshotContent
	}

	receiptIDs := make(map[string]struct{})
	for profileID, profile := range payload.Profiles {
		if profile == nil || strings.TrimSpace(profileID) == "" || profileID != profile.ProfileID {
			return errSnapshotContent
		}
		if strings.TrimSpace(profile.ProfileID) == "" || profile.Version < 1 || profile.Relations < 0 {
			return errSnapshotContent
		}
		switch profile.State {
		case ProfileStateActive:
			if profile.BlockedByCaseID != "" {
				return errSnapshotContent
			}
		case ProfileStateFrozen:
			if profile.BlockedByCaseID == "" {
				return errSnapshotContent
			}
			blockingCase, ok := payload.Cases[profile.BlockedByCaseID]
			if !ok || blockingCase == nil {
				return errSnapshotContent
			}
			if blockingCase.KeepProfileID != profileID && blockingCase.MergedProfileID != profileID {
				return errSnapshotContent
			}
			if blockingCase.State != MergeStateAwaiting && blockingCase.State != MergeStateMergeable {
				return errSnapshotContent
			}
		case ProfileStateMerged:
			if profile.BlockedByCaseID != "" || profile.Relations != 0 {
				return errSnapshotContent
			}
		default:
			return errSnapshotContent
		}
	}

	for caseID, caseRecord := range payload.Cases {
		if caseRecord == nil || caseID != caseRecord.CaseID || strings.TrimSpace(caseID) == "" {
			return errSnapshotContent
		}
		if strings.TrimSpace(caseRecord.KeepProfileID) == "" || strings.TrimSpace(caseRecord.MergedProfileID) == "" ||
			caseRecord.KeepProfileID == caseRecord.MergedProfileID {
			return errSnapshotContent
		}
		keep, keepOK := payload.Profiles[caseRecord.KeepProfileID]
		merged, mergedOK := payload.Profiles[caseRecord.MergedProfileID]
		if !keepOK || !mergedOK || keep == nil || merged == nil {
			return errSnapshotContent
		}
		if caseRecord.OpenedAt.IsZero() || !caseRecord.ExpiresAt.After(caseRecord.OpenedAt) {
			return errSnapshotContent
		}
		if caseRecord.Confirmed < 0 || caseRecord.Confirmed > 2 ||
			caseRecord.KeepVersionAtOpen < 1 || caseRecord.MergedVersionAtOpen < 1 ||
			caseRecord.KeepRelationsAtOpen < 0 || caseRecord.MergedRelationsAtOpen < 0 {
			return errSnapshotContent
		}

		confirmedCount := 0
		confirmedActors := make(map[string]bool)
		for _, answer := range caseRecord.Consents {
			if answer.CaseID != caseID || answer.RespondedAt.IsZero() {
				return errSnapshotContent
			}
			if answer.ProfileID != caseRecord.KeepProfileID && answer.ProfileID != caseRecord.MergedProfileID {
				return errSnapshotContent
			}
			switch answer.State {
			case ConsentStateConfirmed:
				if confirmedActors[answer.ProfileID] {
					return errSnapshotContent
				}
				confirmedActors[answer.ProfileID] = true
				confirmedCount++
			case ConsentStateDeclined:
			default:
				return errSnapshotContent
			}
		}
		if confirmedCount != caseRecord.Confirmed {
			return errSnapshotContent
		}

		switch caseRecord.State {
		case MergeStateAwaiting:
			if caseRecord.Confirmed == 2 || hasDeclinedAnswer(caseRecord) {
				return errSnapshotContent
			}
			if !snapshotPairFrozen(caseRecord, keep, merged) || !snapshotBaselineVersions(caseRecord, keep, merged) {
				return errSnapshotContent
			}
			if keep.Relations != caseRecord.KeepRelationsAtOpen || merged.Relations != caseRecord.MergedRelationsAtOpen {
				return errSnapshotContent
			}
		case MergeStateMergeable:
			if caseRecord.Confirmed != 2 || hasDeclinedAnswer(caseRecord) ||
				!confirmedActors[caseRecord.KeepProfileID] || !confirmedActors[caseRecord.MergedProfileID] {
				return errSnapshotContent
			}
			if !snapshotPairFrozen(caseRecord, keep, merged) || !snapshotBaselineVersions(caseRecord, keep, merged) {
				return errSnapshotContent
			}
			if keep.Relations != caseRecord.KeepRelationsAtOpen || merged.Relations != caseRecord.MergedRelationsAtOpen {
				return errSnapshotContent
			}
		case MergeStateRejected:
			if !hasDeclinedAnswer(caseRecord) || !snapshotPairActive(caseRecord, keep, merged) ||
				!snapshotBaselineVersions(caseRecord, keep, merged) {
				return errSnapshotContent
			}
			if keep.Relations != caseRecord.KeepRelationsAtOpen || merged.Relations != caseRecord.MergedRelationsAtOpen {
				return errSnapshotContent
			}
		case MergeStateCancelled, MergeStateExpired:
			if !snapshotPairActive(caseRecord, keep, merged) || !snapshotBaselineVersions(caseRecord, keep, merged) {
				return errSnapshotContent
			}
			if keep.Relations != caseRecord.KeepRelationsAtOpen || merged.Relations != caseRecord.MergedRelationsAtOpen {
				return errSnapshotContent
			}
		case MergeStateMerged:
			receipt, receiptOK := payload.Receipts[caseID]
			if !receiptOK || receipt.ReceiptID == "" || receipt.CaseID != caseID || receipt.CreatedAt.IsZero() {
				return errSnapshotContent
			}
			if receipt.KeepProfileID != caseRecord.KeepProfileID || receipt.MergedProfileID != caseRecord.MergedProfileID ||
				receipt.RelationsMoved != caseRecord.KeepRelationsAtOpen+caseRecord.MergedRelationsAtOpen {
				return errSnapshotContent
			}
			if caseRecord.Confirmed != 2 || keep.State != ProfileStateActive || keep.BlockedByCaseID != "" {
				return errSnapshotContent
			}
			if merged.State != ProfileStateMerged || merged.Relations != 0 || merged.BlockedByCaseID != "" {
				return errSnapshotContent
			}
			if keep.Version != caseRecord.KeepVersionAtOpen+1 ||
				keep.Relations != caseRecord.KeepRelationsAtOpen+caseRecord.MergedRelationsAtOpen {
				return errSnapshotContent
			}
		default:
			return errSnapshotContent
		}
	}

	for caseID, receipt := range payload.Receipts {
		caseRecord, ok := payload.Cases[caseID]
		if !ok || caseRecord == nil || caseRecord.State != MergeStateMerged {
			return errSnapshotContent
		}
		if receipt.ReceiptID == "" || receipt.CaseID != caseID || receipt.CreatedAt.IsZero() || receipt.RelationsMoved < 0 {
			return errSnapshotContent
		}
		if _, exists := receiptIDs[receipt.ReceiptID]; exists {
			return errSnapshotContent
		}
		receiptIDs[receipt.ReceiptID] = struct{}{}
	}
	if payload.ReceiptCounter < len(payload.Receipts) {
		return errSnapshotContent
	}
	return nil
}

func snapshotPairFrozen(caseRecord *caseRecord, keep, merged *profileRecord) bool {
	return keep.State == ProfileStateFrozen && keep.BlockedByCaseID == caseRecord.CaseID &&
		merged.State == ProfileStateFrozen && merged.BlockedByCaseID == caseRecord.CaseID
}

func snapshotPairActive(caseRecord *caseRecord, keep, merged *profileRecord) bool {
	return keep.State == ProfileStateActive && keep.BlockedByCaseID == "" &&
		merged.State == ProfileStateActive && merged.BlockedByCaseID == ""
}

func snapshotBaselineVersions(caseRecord *caseRecord, keep, merged *profileRecord) bool {
	return keep.Version == caseRecord.KeepVersionAtOpen && merged.Version == caseRecord.MergedVersionAtOpen
}
