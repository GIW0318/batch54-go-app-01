package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidVersionID    = errors.New("invalid version id")
	ErrVersionExists       = errors.New("version already registered")
	ErrVersionNotFound     = errors.New("version not found")
	ErrInvalidSensitivity  = errors.New("invalid sensitivity level")
	ErrInvalidRecipientID  = errors.New("invalid recipient id")
	ErrVersionRetired      = errors.New("version no longer accepts downloads")
	ErrSessionNotFound     = errors.New("download session not found")
	ErrSessionClosed       = errors.New("download session already closed")
	ErrSessionLimit        = errors.New("download session limit reached")
	ErrInvalidProgress     = errors.New("invalid download progress")
	ErrProgressRegression  = errors.New("download progress moved backwards")
	ErrSessionNotCompleted = errors.New("download session did not complete")
	ErrResidualNotFound    = errors.New("residual copy not found")
	ErrResidualState       = errors.New("residual copy state conflict")
	ErrBadSnapshot         = errors.New("malformed retirement snapshot")
)

// Version states.
const (
	VersionActive   = "active"
	VersionRetiring = "retiring"
	VersionRetired  = "retired"
)

// Sensitivity levels select the retirement policy.
const (
	SensitivityHigh   = "high"
	SensitivityNormal = "normal"
)

// Download session states.
const (
	SessionStateOpen      = "open"
	SessionStateCompleted = "completed"
	SessionStateCut       = "cut"
	SessionStateExpired   = "expired"
)

// Residual copy states.
const (
	ResidualStateRecorded     = "recorded"
	ResidualStateNotified     = "notified"
	ResidualStateAcknowledged = "acknowledged"
)

const (
	cutReasonRetired     = "version-retired"
	cutReasonGraceExpiry = "grace-expired"
	snapshotFormat       = "file-version-retirement/v1"
)

// RetirementConfig bounds one version catalogue.
type RetirementConfig struct {
	GracePeriod time.Duration
	MaxSessions int
}

// VersionRecord is the pre-retirement view of an object version.
type VersionRecord struct {
	VersionID    string
	State        string
	RegisteredAt time.Time
}

// RetirementCase is the irreversible retirement of one version.
type RetirementCase struct {
	VersionID     string
	Sensitivity   string
	State         string
	RequestedAt   time.Time
	GraceDeadline time.Time
	RetiredAt     time.Time
	CutSessions   int
}

// DownloadSession is one in-flight or finished download.
type DownloadSession struct {
	SessionID   string
	VersionID   string
	RecipientID string
	State       string
	Bytes       int64
	Partial     bool
	OpenedAt    time.Time
	ClosedAt    time.Time
	Reason      string
}

// ResidualCopy records a download that completed before retirement took it away.
type ResidualCopy struct {
	ResidualID  string
	SessionID   string
	VersionID   string
	RecipientID string
	Bytes       int64
	State       string
	RecordedAt  time.Time
	NotifiedAt  time.Time
}

// FileVersionRetirement manages version retirement and in-flight downloads.
type FileVersionRetirement struct {
	mu sync.Mutex

	cfg RetirementConfig
	now time.Time

	versionOrder []string
	versions     map[string]VersionRecord
	retirements  map[string]RetirementCase

	sessionOrder    []string
	sessions        map[string]DownloadSession
	sessionsByVer   map[string][]string
	nextSessionSeq  uint64
	residualOrder   []string
	residuals       map[string]ResidualCopy
	residualBySess  map[string]string
	residualsByVer  map[string][]string
	nextResidualSeq uint64
}

// NewFileVersionRetirement builds an empty retirement registry.
func NewFileVersionRetirement(cfg RetirementConfig) *FileVersionRetirement {
	return &FileVersionRetirement{
		cfg:            cfg,
		versions:       make(map[string]VersionRecord),
		retirements:    make(map[string]RetirementCase),
		sessions:       make(map[string]DownloadSession),
		sessionsByVer:  make(map[string][]string),
		residuals:      make(map[string]ResidualCopy),
		residualBySess: make(map[string]string),
		residualsByVer: make(map[string][]string),
	}
}

// Config returns the budgets the registry was built with.
func (f *FileVersionRetirement) Config() RetirementConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// SetNow moves the clock used for grace deadlines.
func (f *FileVersionRetirement) SetNow(now time.Time) {
	f.mu.Lock()
	f.now = now
	f.mu.Unlock()
}

// RegisterVersion opens a version in the active state.
func (f *FileVersionRetirement) RegisterVersion(versionID string) (VersionRecord, error) {
	if strings.TrimSpace(versionID) == "" {
		return VersionRecord{}, ErrInvalidVersionID
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, exists := f.versions[versionID]; exists {
		return VersionRecord{}, ErrVersionExists
	}

	record := VersionRecord{
		VersionID:    versionID,
		State:        VersionActive,
		RegisteredAt: f.now,
	}
	f.versionOrder = append(f.versionOrder, versionID)
	f.versions[versionID] = record
	return record, nil
}

// RetireVersion retires a version under the chosen sensitivity policy.
func (f *FileVersionRetirement) RetireVersion(versionID, sensitivity string) (RetirementCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if existing, ok := f.retirements[versionID]; ok {
		return existing, nil
	}

	version, ok := f.versions[versionID]
	if !ok {
		return RetirementCase{}, ErrVersionNotFound
	}
	if !validSensitivity(sensitivity) {
		return RetirementCase{}, ErrInvalidSensitivity
	}

	retirement := RetirementCase{
		VersionID:   versionID,
		Sensitivity: sensitivity,
		RequestedAt: f.now,
	}
	switch sensitivity {
	case SensitivityHigh:
		retirement.State = VersionRetired
		retirement.RetiredAt = f.now
		version.State = VersionRetired
		f.versions[versionID] = version
		retirement.CutSessions = f.cutOpenSessionsLocked(versionID, cutReasonRetired, f.now)
	case SensitivityNormal:
		retirement.State = VersionRetiring
		retirement.GraceDeadline = f.now.Add(f.cfg.GracePeriod)
		version.State = VersionRetiring
		f.versions[versionID] = version
	}

	f.retirements[versionID] = retirement
	return retirement, nil
}

// OpenSession opens a download session for an active version.
func (f *FileVersionRetirement) OpenSession(versionID, recipientID string) (DownloadSession, error) {
	if strings.TrimSpace(recipientID) == "" {
		return DownloadSession{}, ErrInvalidRecipientID
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	version, ok := f.versions[versionID]
	if !ok {
		return DownloadSession{}, ErrVersionNotFound
	}
	if version.State != VersionActive {
		return DownloadSession{}, ErrVersionRetired
	}
	if len(f.sessionsByVer[versionID]) >= f.cfg.MaxSessions {
		return DownloadSession{}, ErrSessionLimit
	}

	f.nextSessionSeq++
	session := DownloadSession{
		SessionID:   fmt.Sprintf("session-%d", f.nextSessionSeq),
		VersionID:   versionID,
		RecipientID: recipientID,
		State:       SessionStateOpen,
		OpenedAt:    f.now,
	}
	f.sessionOrder = append(f.sessionOrder, session.SessionID)
	f.sessions[session.SessionID] = session
	f.sessionsByVer[versionID] = append(f.sessionsByVer[versionID], session.SessionID)
	return session, nil
}

// ReportProgress records bytes transferred for an open session.
func (f *FileVersionRetirement) ReportProgress(sessionID string, bytes int64) (DownloadSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	session, ok := f.sessions[sessionID]
	if !ok {
		return DownloadSession{}, ErrSessionNotFound
	}
	f.sweepLocked(f.now)
	session = f.sessions[sessionID]
	if session.State != SessionStateOpen {
		return DownloadSession{}, ErrSessionClosed
	}
	if bytes < 0 {
		return DownloadSession{}, ErrInvalidProgress
	}
	if bytes < session.Bytes {
		return DownloadSession{}, ErrProgressRegression
	}

	session.Bytes = bytes
	f.sessions[sessionID] = session
	return session, nil
}

// CompleteSession closes an open session as completed.
func (f *FileVersionRetirement) CompleteSession(sessionID string) (DownloadSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.sessions[sessionID]; !ok {
		return DownloadSession{}, ErrSessionNotFound
	}
	f.sweepLocked(f.now)
	session := f.sessions[sessionID]
	if session.State != SessionStateOpen {
		return DownloadSession{}, ErrSessionClosed
	}

	session.State = SessionStateCompleted
	session.Partial = false
	session.ClosedAt = f.now
	f.sessions[sessionID] = session
	return session, nil
}

// CutSession closes an open session as cut while keeping its byte count.
func (f *FileVersionRetirement) CutSession(sessionID, reason string) (DownloadSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.sessions[sessionID]; !ok {
		return DownloadSession{}, ErrSessionNotFound
	}
	f.sweepLocked(f.now)
	session := f.sessions[sessionID]
	if session.State != SessionStateOpen {
		return DownloadSession{}, ErrSessionClosed
	}

	session.State = SessionStateCut
	session.Partial = true
	session.ClosedAt = f.now
	session.Reason = reason
	f.sessions[sessionID] = session
	return session, nil
}

// SweepExpired retires versions whose grace period has elapsed.
func (f *FileVersionRetirement) SweepExpired(now time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sweepLocked(now), nil
}

// RetirementState returns the retirement case of a version.
func (f *FileVersionRetirement) RetirementState(versionID string) (RetirementCase, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	retirement, ok := f.retirements[versionID]
	return retirement, ok
}

// Sessions lists the download sessions of a version in open order.
func (f *FileVersionRetirement) Sessions(versionID string) []DownloadSession {
	f.mu.Lock()
	defer f.mu.Unlock()

	ids := f.sessionsByVer[versionID]
	result := make([]DownloadSession, 0, len(ids))
	for _, id := range ids {
		result = append(result, f.sessions[id])
	}
	return result
}

// RegisterResidual records a residual copy for a completed session.
func (f *FileVersionRetirement) RegisterResidual(sessionID string) (ResidualCopy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	session, ok := f.sessions[sessionID]
	if !ok {
		return ResidualCopy{}, ErrSessionNotFound
	}
	if session.State != SessionStateCompleted {
		return ResidualCopy{}, ErrSessionNotCompleted
	}
	if residualID, exists := f.residualBySess[sessionID]; exists {
		return f.residuals[residualID], nil
	}

	f.nextResidualSeq++
	residual := ResidualCopy{
		ResidualID:  fmt.Sprintf("residual-%d", f.nextResidualSeq),
		SessionID:   session.SessionID,
		VersionID:   session.VersionID,
		RecipientID: session.RecipientID,
		Bytes:       session.Bytes,
		State:       ResidualStateRecorded,
		RecordedAt:  f.now,
	}
	f.residualOrder = append(f.residualOrder, residual.ResidualID)
	f.residuals[residual.ResidualID] = residual
	f.residualBySess[sessionID] = residual.ResidualID
	f.residualsByVer[session.VersionID] = append(f.residualsByVer[session.VersionID], residual.ResidualID)
	return residual, nil
}

// MarkNotified records that the recipient was told about a residual copy.
func (f *FileVersionRetirement) MarkNotified(residualID string) (ResidualCopy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	residual, ok := f.residuals[residualID]
	if !ok {
		return ResidualCopy{}, ErrResidualNotFound
	}
	switch residual.State {
	case ResidualStateRecorded:
		residual.State = ResidualStateNotified
		residual.NotifiedAt = f.now
		f.residuals[residualID] = residual
		return residual, nil
	case ResidualStateNotified, ResidualStateAcknowledged:
		return residual, nil
	default:
		return ResidualCopy{}, ErrResidualState
	}
}

// MarkAcknowledged records that the recipient acknowledged a residual copy.
func (f *FileVersionRetirement) MarkAcknowledged(residualID string) (ResidualCopy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	residual, ok := f.residuals[residualID]
	if !ok {
		return ResidualCopy{}, ErrResidualNotFound
	}
	switch residual.State {
	case ResidualStateRecorded:
		return ResidualCopy{}, ErrResidualState
	case ResidualStateNotified:
		residual.State = ResidualStateAcknowledged
		f.residuals[residualID] = residual
		return residual, nil
	case ResidualStateAcknowledged:
		return residual, nil
	default:
		return ResidualCopy{}, ErrResidualState
	}
}

// Residuals lists the residual copies of a version in registration order.
func (f *FileVersionRetirement) Residuals(versionID string) []ResidualCopy {
	f.mu.Lock()
	defer f.mu.Unlock()

	ids := f.residualsByVer[versionID]
	result := make([]ResidualCopy, 0, len(ids))
	for _, id := range ids {
		result = append(result, f.residuals[id])
	}
	return result
}

// Snapshot serializes versions, retirements, sessions and residuals.
func (f *FileVersionRetirement) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	snapshot := retirementSnapshot{
		Config:          f.cfg,
		VersionOrder:    append([]string(nil), f.versionOrder...),
		Versions:        make(map[string]VersionRecord, len(f.versions)),
		Retirements:     make(map[string]RetirementCase, len(f.retirements)),
		SessionOrder:    append([]string(nil), f.sessionOrder...),
		Sessions:        make(map[string]DownloadSession, len(f.sessions)),
		ResidualOrder:   append([]string(nil), f.residualOrder...),
		Residuals:       make(map[string]ResidualCopy, len(f.residuals)),
		NextSessionSeq:  f.nextSessionSeq,
		NextResidualSeq: f.nextResidualSeq,
	}
	for id, version := range f.versions {
		snapshot.Versions[id] = version
	}
	for id, retirement := range f.retirements {
		snapshot.Retirements[id] = retirement
	}
	for id, session := range f.sessions {
		snapshot.Sessions[id] = session
	}
	for id, residual := range f.residuals {
		snapshot.Residuals[id] = residual
	}

	state, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(state)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		State:    state,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// Restore replaces the registry with a snapshot.
func (f *FileVersionRetirement) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || len(envelope.State) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.State)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	var snapshot retirementSnapshot
	if err := json.Unmarshal(envelope.State, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	validated, err := validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	f.mu.Lock()
	f.cfg = validated.cfg
	f.versionOrder = validated.versionOrder
	f.versions = validated.versions
	f.retirements = validated.retirements
	f.sessionOrder = validated.sessionOrder
	f.sessions = validated.sessions
	f.sessionsByVer = validated.sessionsByVer
	f.nextSessionSeq = validated.nextSessionSeq
	f.residualOrder = validated.residualOrder
	f.residuals = validated.residuals
	f.residualBySess = validated.residualBySess
	f.residualsByVer = validated.residualsByVer
	f.nextResidualSeq = validated.nextResidualSeq
	f.mu.Unlock()
	return nil
}

func (f *FileVersionRetirement) cutOpenSessionsLocked(versionID, reason string, at time.Time) int {
	cut := 0
	for _, sessionID := range f.sessionsByVer[versionID] {
		session := f.sessions[sessionID]
		if session.State != SessionStateOpen {
			continue
		}
		session.State = SessionStateCut
		session.Partial = true
		session.ClosedAt = at
		session.Reason = reason
		f.sessions[sessionID] = session
		cut++
	}
	return cut
}

func (f *FileVersionRetirement) sweepLocked(now time.Time) int {
	cut := 0
	for versionID, retirement := range f.retirements {
		if retirement.State != VersionRetiring || now.Before(retirement.GraceDeadline) {
			continue
		}
		retirement.State = VersionRetired
		retirement.RetiredAt = now
		cutAtExpiry := f.cutOpenSessionsLocked(versionID, cutReasonGraceExpiry, now)
		retirement.CutSessions += cutAtExpiry
		cut += cutAtExpiry
		f.retirements[versionID] = retirement

		version := f.versions[versionID]
		version.State = VersionRetired
		f.versions[versionID] = version
	}
	return cut
}

func validSensitivity(sensitivity string) bool {
	return sensitivity == SensitivityHigh || sensitivity == SensitivityNormal
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	State    json.RawMessage `json:"state"`
	Checksum string          `json:"checksum"`
}

type retirementSnapshot struct {
	Config          RetirementConfig           `json:"config"`
	VersionOrder    []string                   `json:"version_order"`
	Versions        map[string]VersionRecord   `json:"versions"`
	Retirements     map[string]RetirementCase  `json:"retirements"`
	SessionOrder    []string                   `json:"session_order"`
	Sessions        map[string]DownloadSession `json:"sessions"`
	ResidualOrder   []string                   `json:"residual_order"`
	Residuals       map[string]ResidualCopy    `json:"residuals"`
	NextSessionSeq  uint64                     `json:"next_session_seq"`
	NextResidualSeq uint64                     `json:"next_residual_seq"`
}

type validatedSnapshot struct {
	cfg             RetirementConfig
	versionOrder    []string
	versions        map[string]VersionRecord
	retirements     map[string]RetirementCase
	sessionOrder    []string
	sessions        map[string]DownloadSession
	sessionsByVer   map[string][]string
	nextSessionSeq  uint64
	residualOrder   []string
	residuals       map[string]ResidualCopy
	residualBySess  map[string]string
	residualsByVer  map[string][]string
	nextResidualSeq uint64
}

func validateSnapshot(snapshot retirementSnapshot) (validatedSnapshot, error) {
	out := validatedSnapshot{
		cfg:             snapshot.Config,
		versionOrder:    append([]string(nil), snapshot.VersionOrder...),
		versions:        make(map[string]VersionRecord, len(snapshot.Versions)),
		retirements:     make(map[string]RetirementCase, len(snapshot.Retirements)),
		sessionOrder:    append([]string(nil), snapshot.SessionOrder...),
		sessions:        make(map[string]DownloadSession, len(snapshot.Sessions)),
		sessionsByVer:   make(map[string][]string),
		nextSessionSeq:  snapshot.NextSessionSeq,
		residualOrder:   append([]string(nil), snapshot.ResidualOrder...),
		residuals:       make(map[string]ResidualCopy, len(snapshot.Residuals)),
		residualBySess:  make(map[string]string),
		residualsByVer:  make(map[string][]string),
		nextResidualSeq: snapshot.NextResidualSeq,
	}

	seenVersions := make(map[string]bool, len(snapshot.VersionOrder))
	for _, id := range snapshot.VersionOrder {
		if strings.TrimSpace(id) == "" || seenVersions[id] {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		seenVersions[id] = true
	}
	if len(seenVersions) != len(snapshot.Versions) {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	for id, version := range snapshot.Versions {
		if !seenVersions[id] || version.VersionID != id ||
			version.State != VersionActive && version.State != VersionRetiring && version.State != VersionRetired {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		out.versions[id] = version
	}

	for id, retirement := range snapshot.Retirements {
		if _, ok := out.versions[id]; !ok || retirement.VersionID != id ||
			!validSensitivity(retirement.Sensitivity) ||
			retirement.State != VersionRetiring && retirement.State != VersionRetired ||
			retirement.CutSessions < 0 {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		version := out.versions[id]
		if version.State != retirement.State {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		out.retirements[id] = retirement
	}
	for id, version := range out.versions {
		_, retired := out.retirements[id]
		if !retired && version.State != VersionActive {
			return validatedSnapshot{}, ErrBadSnapshot
		}
	}

	seenSessions := make(map[string]bool, len(snapshot.SessionOrder))
	for _, id := range snapshot.SessionOrder {
		if strings.TrimSpace(id) == "" || seenSessions[id] {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		seenSessions[id] = true
	}
	if len(seenSessions) != len(snapshot.Sessions) {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	for id, session := range snapshot.Sessions {
		if !seenSessions[id] || session.SessionID != id {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		if _, ok := out.versions[session.VersionID]; !ok ||
			strings.TrimSpace(session.RecipientID) == "" || session.Bytes < 0 {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		switch session.State {
		case SessionStateOpen:
			if session.Partial {
				return validatedSnapshot{}, ErrBadSnapshot
			}
		case SessionStateCompleted:
			if session.Partial {
				return validatedSnapshot{}, ErrBadSnapshot
			}
		case SessionStateCut:
			if !session.Partial {
				return validatedSnapshot{}, ErrBadSnapshot
			}
		case SessionStateExpired:
		default:
			return validatedSnapshot{}, ErrBadSnapshot
		}
		out.sessions[id] = session
		out.sessionsByVer[session.VersionID] = append(out.sessionsByVer[session.VersionID], id)
	}
	if snapshot.NextSessionSeq < uint64(len(out.sessions)) {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	for _, id := range out.versionOrder {
		if out.cfg.MaxSessions >= 0 && len(out.sessionsByVer[id]) > out.cfg.MaxSessions {
			return validatedSnapshot{}, ErrBadSnapshot
		}
	}

	seenResiduals := make(map[string]bool, len(snapshot.ResidualOrder))
	for _, id := range snapshot.ResidualOrder {
		if strings.TrimSpace(id) == "" || seenResiduals[id] {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		seenResiduals[id] = true
	}
	if len(seenResiduals) != len(snapshot.Residuals) {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	for id, residual := range snapshot.Residuals {
		if !seenResiduals[id] || residual.ResidualID != id {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		session, ok := out.sessions[residual.SessionID]
		if !ok || session.State != SessionStateCompleted ||
			residual.VersionID != session.VersionID ||
			residual.RecipientID != session.RecipientID ||
			residual.Bytes != session.Bytes ||
			residual.State != ResidualStateRecorded &&
				residual.State != ResidualStateNotified &&
				residual.State != ResidualStateAcknowledged {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		if _, duplicate := out.residualBySess[residual.SessionID]; duplicate {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		out.residuals[id] = residual
		out.residualBySess[residual.SessionID] = id
		out.residualsByVer[residual.VersionID] = append(out.residualsByVer[residual.VersionID], id)
	}
	if snapshot.NextResidualSeq < uint64(len(out.residuals)) {
		return validatedSnapshot{}, ErrBadSnapshot
	}

	return out, nil
}
