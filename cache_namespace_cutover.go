package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrInvalidCutover    = errors.New("invalid cutover")
	ErrInvalidNamespace  = errors.New("invalid namespace")
	ErrNamespaceConflict = errors.New("old and new namespace are identical")
	ErrCutoverExists     = errors.New("cutover already exists")
	ErrCutoverNotFound   = errors.New("cutover not found")
	ErrTenantLimit       = errors.New("tenant limit reached")
	ErrInvalidPercent    = errors.New("gray percent not allowed")
	ErrStateConflict     = errors.New("cutover state conflict")
	ErrDualWriteFailed   = errors.New("dual write failed on one side")
	ErrDualWritePending  = errors.New("dual write not confirmed")
	ErrRollbackWindow    = errors.New("rollback window closed")
	ErrRollbackUsed      = errors.New("rollback already used")
	ErrNamespaceFull     = errors.New("namespace key limit reached")
	ErrCutoverRolledBack = errors.New("cutover already rolled back")
	ErrBadSnapshot       = errors.New("malformed cutover snapshot")
)

// Cutover phases.
const (
	PhaseShadowRead = "shadow_read"
	PhaseGrayRead   = "gray_read"
	PhaseFullRead   = "full_read"
	PhaseCutOver    = "cut_over"
	PhaseRolledBack = "rolled_back"
)

// Write modes.
const (
	WriteModeDual      = "dual"
	WriteModeSingleOld = "single_old"
	WriteModeSingleNew = "single_new"
)

const (
	grayStepTen           = 10
	grayStepFifty         = 50
	grayStepHundred       = 100
	defaultRollbackWindow = 24 * time.Hour
	snapshotVersion       = 1
)

// CutoverConfig carries the hard limits of the module.
type CutoverConfig struct {
	GraySteps           []int
	MaxTenants          int
	MaxKeysPerNamespace int
	RollbackWindow      time.Duration
}

// CutoverSpec is the creation payload of one tenant namespace switch.
type CutoverSpec struct {
	TenantID     string
	OldNamespace string
	NewNamespace string
}

// CutoverState is the phase record of one tenant namespace switch.
type CutoverState struct {
	CutoverID        string
	TenantID         string
	OldNamespace     string
	NewNamespace     string
	Phase            string
	WriteMode        string
	GrayPercent      int
	RollbackDeadline time.Time
	RolledBack       bool
	Reason           string
}

// ReadResult reports which single namespace served one key lookup.
type ReadResult struct {
	TenantID  string
	Key       string
	Namespace string
	Value     string
	Hit       bool
	Phase     string
}

// WriteResult reports which namespaces accepted one key write.
type WriteResult struct {
	TenantID   string
	Key        string
	Mode       string
	OldWritten bool
	NewWritten bool
}

// DualWriteStatus is the confirmation bookkeeping of dual writes.
type DualWriteStatus struct {
	Mode           string
	DualWrites     int
	LastOldWritten bool
	LastNewWritten bool
	Confirmed      bool
	FailedSide     string
}

// NamespaceStatus is one namespace and its key count.
type NamespaceStatus struct {
	Namespace string
	Available bool
	Keys      int
}

type cutoverRecord struct {
	state         CutoverState
	dual          DualWriteStatus
	dualAttempted bool
}

type namespaceData struct {
	available bool
	values    map[string]string
}

// CacheNamespaceCutover owns tenant cutover phases and namespace contents.
type CacheNamespaceCutover struct {
	mu         sync.Mutex
	cfg        CutoverConfig
	now        time.Time
	cutovers   map[string]*cutoverRecord
	namespaces map[string]*namespaceData
}

var cutoverSequence uint64

// NewCacheNamespaceCutover builds an empty module with the given limits.
func NewCacheNamespaceCutover(cfg CutoverConfig) *CacheNamespaceCutover {
	cfg.GraySteps = append([]int(nil), cfg.GraySteps...)
	return &CacheNamespaceCutover{
		cfg:        cfg,
		now:        time.Now(),
		cutovers:   make(map[string]*cutoverRecord),
		namespaces: make(map[string]*namespaceData),
	}
}

// Config returns the limits the module was built with.
func (c *CacheNamespaceCutover) Config() CutoverConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg := c.cfg
	cfg.GraySteps = append([]int(nil), cfg.GraySteps...)
	return cfg
}

// SetNow moves the module clock used for the rollback window.
func (c *CacheNamespaceCutover) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// CreateCutover registers a tenant switch in the shadow read phase.
func (c *CacheNamespaceCutover) CreateCutover(spec CutoverSpec) (CutoverState, error) {
	tenantID := strings.TrimSpace(spec.TenantID)
	oldNamespace := strings.TrimSpace(spec.OldNamespace)
	newNamespace := strings.TrimSpace(spec.NewNamespace)
	if tenantID == "" {
		return CutoverState{}, ErrInvalidCutover
	}
	if oldNamespace == "" || newNamespace == "" {
		return CutoverState{}, ErrInvalidNamespace
	}
	if oldNamespace == newNamespace {
		return CutoverState{}, ErrNamespaceConflict
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	existing, exists := c.cutovers[tenantID]
	if exists && existing.state.Phase != PhaseRolledBack {
		return CutoverState{}, ErrCutoverExists
	}
	if !exists && c.cfg.MaxTenants > 0 && len(c.cutovers) >= c.cfg.MaxTenants {
		return CutoverState{}, ErrTenantLimit
	}

	c.ensureNamespaceLocked(oldNamespace)
	c.ensureNamespaceLocked(newNamespace)

	sequence := atomic.AddUint64(&cutoverSequence, 1)
	state := CutoverState{
		CutoverID:        fmt.Sprintf("cutover-%d-%d", time.Now().UnixNano(), sequence),
		TenantID:         tenantID,
		OldNamespace:     oldNamespace,
		NewNamespace:     newNamespace,
		Phase:            PhaseShadowRead,
		WriteMode:        WriteModeDual,
		GrayPercent:      grayStepTen,
		RollbackDeadline: c.now.Add(c.rollbackWindowLocked()),
	}
	c.cutovers[tenantID] = &cutoverRecord{
		state: state,
		dual:  DualWriteStatus{Mode: WriteModeDual},
	}
	return state, nil
}

// SetGrayPercent selects the share of sessions reading the new namespace.
func (c *CacheNamespaceCutover) SetGrayPercent(tenantID string, percent int) (CutoverState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return CutoverState{}, ErrCutoverNotFound
	}
	if record.state.Phase != PhaseGrayRead {
		return record.state, ErrStateConflict
	}
	if !c.grayPercentAllowedLocked(percent) {
		return record.state, ErrInvalidPercent
	}
	record.state.GrayPercent = percent
	return record.state, nil
}

// AdvancePhase moves shadow read to gray read and gray read to full read.
func (c *CacheNamespaceCutover) AdvancePhase(tenantID string) (CutoverState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return CutoverState{}, ErrCutoverNotFound
	}
	if record.state.Phase == PhaseRolledBack {
		return record.state, ErrCutoverRolledBack
	}
	if err := dualWriteGate(record); err != nil {
		return record.state, err
	}

	switch record.state.Phase {
	case PhaseShadowRead:
		record.state.Phase = PhaseGrayRead
	case PhaseGrayRead:
		if record.state.GrayPercent != grayStepHundred {
			return record.state, ErrStateConflict
		}
		record.state.Phase = PhaseFullRead
	default:
		return record.state, ErrStateConflict
	}
	return record.state, nil
}

// ConfirmDualWrite records the two-sided confirmation of dual writes.
func (c *CacheNamespaceCutover) ConfirmDualWrite(tenantID string, oldConfirmed, newConfirmed bool) (DualWriteStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return DualWriteStatus{}, ErrCutoverNotFound
	}
	if record.state.Phase == PhaseRolledBack {
		return record.dual, ErrCutoverRolledBack
	}
	if record.state.Phase == PhaseCutOver {
		return record.dual, ErrStateConflict
	}

	record.dual.Mode = WriteModeDual
	record.dual.LastOldWritten = oldConfirmed
	record.dual.LastNewWritten = newConfirmed
	record.dualAttempted = true
	if oldConfirmed && newConfirmed {
		record.dual.Confirmed = true
		record.dual.FailedSide = ""
		return record.dual, nil
	}
	record.dual.Confirmed = false
	record.dual.FailedSide = failedSideFor(oldConfirmed, newConfirmed)
	return record.dual, ErrDualWriteFailed
}

// CompleteCutover moves full read to the final phase with new-only writes.
func (c *CacheNamespaceCutover) CompleteCutover(tenantID string) (CutoverState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return CutoverState{}, ErrCutoverNotFound
	}
	if record.state.Phase == PhaseRolledBack {
		return record.state, ErrCutoverRolledBack
	}
	if record.state.Phase != PhaseFullRead {
		return record.state, ErrStateConflict
	}
	if err := dualWriteGate(record); err != nil {
		return record.state, err
	}

	record.state.Phase = PhaseCutOver
	record.state.WriteMode = WriteModeSingleNew
	return record.state, nil
}

// Rollback returns every read and write to the old namespace.
func (c *CacheNamespaceCutover) Rollback(tenantID, reason string) (CutoverState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return CutoverState{}, ErrCutoverNotFound
	}
	if record.state.RolledBack || record.state.Phase == PhaseRolledBack {
		return record.state, ErrRollbackUsed
	}
	if c.now.After(record.state.RollbackDeadline) {
		return record.state, ErrRollbackWindow
	}

	record.state.Phase = PhaseRolledBack
	record.state.WriteMode = WriteModeSingleOld
	record.state.RolledBack = true
	record.state.Reason = reason
	return record.state, nil
}

// WriteKey writes one key according to the tenant phase.
func (c *CacheNamespaceCutover) WriteKey(tenantID, key, value string) (WriteResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return WriteResult{}, ErrCutoverNotFound
	}

	switch record.state.Phase {
	case PhaseShadowRead, PhaseGrayRead, PhaseFullRead:
		return c.dualWriteKeyLocked(record, key, value)
	case PhaseCutOver:
		return c.singleWriteKeyLocked(record, record.state.NewNamespace, WriteModeSingleNew, key, value)
	case PhaseRolledBack:
		return c.singleWriteKeyLocked(record, record.state.OldNamespace, WriteModeSingleOld, key, value)
	default:
		return WriteResult{}, ErrStateConflict
	}
}

// ReadKey reads one key from exactly one namespace of the tenant phase.
func (c *CacheNamespaceCutover) ReadKey(tenantID, sessionID, key string) (ReadResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cutovers[tenantID]
	if !ok {
		return ReadResult{}, ErrCutoverNotFound
	}

	namespace := ""
	switch record.state.Phase {
	case PhaseShadowRead, PhaseRolledBack:
		namespace = record.state.OldNamespace
	case PhaseGrayRead:
		if SessionBucket(tenantID, sessionID) < record.state.GrayPercent {
			namespace = record.state.NewNamespace
		} else {
			namespace = record.state.OldNamespace
		}
	case PhaseFullRead, PhaseCutOver:
		namespace = record.state.NewNamespace
	default:
		return ReadResult{}, ErrStateConflict
	}

	result := ReadResult{
		TenantID:  tenantID,
		Key:       key,
		Namespace: namespace,
		Phase:     record.state.Phase,
	}
	data := c.namespaces[namespace]
	if data == nil || !data.available {
		return result, nil
	}
	value, found := data.values[key]
	if !found {
		return result, nil
	}
	result.Value = value
	result.Hit = true
	return result, nil
}

// QueryPhase returns one tenant cutover record.
func (c *CacheNamespaceCutover) QueryPhase(tenantID string) (CutoverState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, ok := c.cutovers[tenantID]
	if !ok {
		return CutoverState{}, false
	}
	return record.state, true
}

// QueryDualWrite returns the dual write bookkeeping of one tenant.
func (c *CacheNamespaceCutover) QueryDualWrite(tenantID string) (DualWriteStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, ok := c.cutovers[tenantID]
	if !ok {
		return DualWriteStatus{}, false
	}
	return record.dual, true
}

// SetNamespaceStatus marks one namespace available or unavailable.
func (c *CacheNamespaceCutover) SetNamespaceStatus(namespace string, available bool) error {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return ErrInvalidNamespace
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.namespaces[namespace]
	if !ok {
		return ErrInvalidNamespace
	}
	data.available = available
	return nil
}

// SeedNamespace preloads one key into a namespace without a tenant write.
func (c *CacheNamespaceCutover) SeedNamespace(namespace, key, value string) (NamespaceStatus, error) {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return NamespaceStatus{}, ErrInvalidNamespace
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	data, ok := c.namespaces[namespace]
	if ok && c.namespaceKeyLimitReachedLocked(data, key) {
		return NamespaceStatus{Namespace: namespace, Available: data.available, Keys: len(data.values)}, ErrNamespaceFull
	}
	if !ok {
		data = &namespaceData{available: true, values: make(map[string]string)}
		c.namespaces[namespace] = data
	}
	data.values[key] = value
	return NamespaceStatus{Namespace: namespace, Available: data.available, Keys: len(data.values)}, nil
}

// NamespaceKeys returns the keys of one namespace in ascending order.
func (c *CacheNamespaceCutover) NamespaceKeys(namespace string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.namespaces[namespace]
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(data.values))
	for key := range data.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// SessionBucket returns the stable bucket between 0 and 99 that gray routing
// uses for one tenant and session pair. The same pair always maps to the same
// bucket, so a gray percent can be reproduced before and after a write.
func (c *CacheNamespaceCutover) SessionBucket(tenantID, sessionID string) int {
	return SessionBucket(tenantID, sessionID)
}

// Snapshot serialises phases, namespaces and confirmations for recovery.
func (c *CacheNamespaceCutover) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotVersion,
		Cutovers:   make([]snapshotCutover, 0, len(c.cutovers)),
		Namespaces: make([]snapshotNamespace, 0, len(c.namespaces)),
	}

	tenantIDs := make([]string, 0, len(c.cutovers))
	for tenantID := range c.cutovers {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)
	for _, tenantID := range tenantIDs {
		record := c.cutovers[tenantID]
		payload.Cutovers = append(payload.Cutovers, snapshotCutover{
			CutoverID:        record.state.CutoverID,
			TenantID:         record.state.TenantID,
			OldNamespace:     record.state.OldNamespace,
			NewNamespace:     record.state.NewNamespace,
			Phase:            record.state.Phase,
			WriteMode:        record.state.WriteMode,
			GrayPercent:      record.state.GrayPercent,
			RollbackDeadline: record.state.RollbackDeadline,
			RolledBack:       record.state.RolledBack,
			Reason:           record.state.Reason,
			Dual:             record.dual,
			DualAttempted:    record.dualAttempted,
		})
	}

	namespaceNames := make([]string, 0, len(c.namespaces))
	for namespace := range c.namespaces {
		namespaceNames = append(namespaceNames, namespace)
	}
	sort.Strings(namespaceNames)
	for _, namespace := range namespaceNames {
		data := c.namespaces[namespace]
		values := make(map[string]string, len(data.values))
		for key, value := range data.values {
			values[key] = value
		}
		payload.Namespaces = append(payload.Namespaces, snapshotNamespace{
			Namespace: namespace,
			Available: data.available,
			Values:    values,
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the module content with a snapshot payload.
func (c *CacheNamespaceCutover) Restore(data []byte) error {
	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := c.validateSnapshot(&payload); err != nil {
		return ErrBadSnapshot
	}

	cutovers := make(map[string]*cutoverRecord, len(payload.Cutovers))
	for _, stored := range payload.Cutovers {
		state := CutoverState{
			CutoverID:        stored.CutoverID,
			TenantID:         stored.TenantID,
			OldNamespace:     stored.OldNamespace,
			NewNamespace:     stored.NewNamespace,
			Phase:            stored.Phase,
			WriteMode:        stored.WriteMode,
			GrayPercent:      stored.GrayPercent,
			RollbackDeadline: stored.RollbackDeadline,
			RolledBack:       stored.RolledBack,
			Reason:           stored.Reason,
		}
		cutovers[state.TenantID] = &cutoverRecord{
			state:         state,
			dual:          stored.Dual,
			dualAttempted: stored.DualAttempted,
		}
	}

	namespaces := make(map[string]*namespaceData, len(payload.Namespaces))
	for _, stored := range payload.Namespaces {
		values := make(map[string]string, len(stored.Values))
		for key, value := range stored.Values {
			values[key] = value
		}
		namespaces[stored.Namespace] = &namespaceData{
			available: stored.Available,
			values:    values,
		}
	}

	c.mu.Lock()
	c.cutovers = cutovers
	c.namespaces = namespaces
	c.mu.Unlock()
	return nil
}

func (c *CacheNamespaceCutover) dualWriteKeyLocked(record *cutoverRecord, key, value string) (WriteResult, error) {
	oldData := c.namespaces[record.state.OldNamespace]
	newData := c.namespaces[record.state.NewNamespace]
	result := WriteResult{
		TenantID: record.state.TenantID,
		Key:      key,
		Mode:     WriteModeDual,
	}
	if oldData == nil || newData == nil {
		return result, ErrStateConflict
	}

	oldAvailable := oldData.available
	newAvailable := newData.available
	if oldAvailable && c.namespaceKeyLimitReachedLocked(oldData, key) {
		return result, ErrNamespaceFull
	}
	if newAvailable && c.namespaceKeyLimitReachedLocked(newData, key) {
		return result, ErrNamespaceFull
	}

	if oldAvailable {
		oldData.values[key] = value
		result.OldWritten = true
	}
	if newAvailable {
		newData.values[key] = value
		result.NewWritten = true
	}

	record.dual.Mode = WriteModeDual
	record.dual.DualWrites++
	record.dual.LastOldWritten = result.OldWritten
	record.dual.LastNewWritten = result.NewWritten
	record.dualAttempted = true
	if result.OldWritten && result.NewWritten {
		record.dual.Confirmed = true
		record.dual.FailedSide = ""
	} else {
		record.dual.Confirmed = false
		record.dual.FailedSide = failedSideFor(result.OldWritten, result.NewWritten)
	}
	return result, nil
}

func (c *CacheNamespaceCutover) singleWriteKeyLocked(record *cutoverRecord, namespace, mode, key, value string) (WriteResult, error) {
	result := WriteResult{
		TenantID: record.state.TenantID,
		Key:      key,
		Mode:     mode,
	}
	data := c.namespaces[namespace]
	if data == nil {
		return result, ErrStateConflict
	}
	if !data.available {
		return result, nil
	}
	if c.namespaceKeyLimitReachedLocked(data, key) {
		return result, ErrNamespaceFull
	}
	data.values[key] = value
	if mode == WriteModeSingleOld {
		result.OldWritten = true
	} else {
		result.NewWritten = true
	}
	return result, nil
}

func (c *CacheNamespaceCutover) namespaceKeyLimitReachedLocked(data *namespaceData, key string) bool {
	if c.cfg.MaxKeysPerNamespace <= 0 {
		return false
	}
	if _, exists := data.values[key]; exists {
		return false
	}
	return len(data.values) >= c.cfg.MaxKeysPerNamespace
}

func (c *CacheNamespaceCutover) ensureNamespaceLocked(namespace string) {
	if _, ok := c.namespaces[namespace]; ok {
		return
	}
	c.namespaces[namespace] = &namespaceData{
		available: true,
		values:    make(map[string]string),
	}
}

func dualWriteGate(record *cutoverRecord) error {
	if !record.dualAttempted {
		return ErrDualWritePending
	}
	if record.dual.Confirmed {
		return nil
	}
	if record.dual.FailedSide != "" {
		return ErrDualWriteFailed
	}
	return ErrDualWritePending
}

func validGrayPercent(percent int) bool {
	switch percent {
	case grayStepTen, grayStepFifty, grayStepHundred:
		return true
	default:
		return false
	}
}

func (c *CacheNamespaceCutover) grayPercentAllowedLocked(percent int) bool {
	if !validGrayPercent(percent) {
		return false
	}
	if len(c.cfg.GraySteps) == 0 {
		return true
	}
	for _, step := range c.cfg.GraySteps {
		if step == percent {
			return true
		}
	}
	return false
}

func (c *CacheNamespaceCutover) rollbackWindowLocked() time.Duration {
	if c.cfg.RollbackWindow <= 0 {
		return defaultRollbackWindow
	}
	return c.cfg.RollbackWindow
}

func failedSideFor(oldWritten, newWritten bool) string {
	switch {
	case !oldWritten && !newWritten:
		return "both"
	case !oldWritten:
		return "old"
	case !newWritten:
		return "new"
	default:
		return ""
	}
}

// SessionBucket returns a stable bucket from a tenant/session pair.
func SessionBucket(tenantID, sessionID string) int {
	const (
		fnvOffset uint32 = 2166136261
		fnvPrime  uint32 = 16777619
	)
	hash := fnvOffset
	for _, b := range []byte(tenantID) {
		hash ^= uint32(b)
		hash *= fnvPrime
	}
	hash ^= uint32(0)
	hash *= fnvPrime
	for _, b := range []byte(sessionID) {
		hash ^= uint32(b)
		hash *= fnvPrime
	}
	return int(hash % 100)
}

type snapshotPayload struct {
	Version    int                 `json:"version"`
	Cutovers   []snapshotCutover   `json:"cutovers"`
	Namespaces []snapshotNamespace `json:"namespaces"`
}

type snapshotCutover struct {
	CutoverID        string          `json:"cutover_id"`
	TenantID         string          `json:"tenant_id"`
	OldNamespace     string          `json:"old_namespace"`
	NewNamespace     string          `json:"new_namespace"`
	Phase            string          `json:"phase"`
	WriteMode        string          `json:"write_mode"`
	GrayPercent      int             `json:"gray_percent"`
	RollbackDeadline time.Time       `json:"rollback_deadline"`
	RolledBack       bool            `json:"rolled_back"`
	Reason           string          `json:"reason"`
	Dual             DualWriteStatus `json:"dual_write"`
	DualAttempted    bool            `json:"dual_attempted"`
}

type snapshotNamespace struct {
	Namespace string            `json:"namespace"`
	Available bool              `json:"available"`
	Values    map[string]string `json:"values"`
}

func (c *CacheNamespaceCutover) validateSnapshot(payload *snapshotPayload) error {
	if payload.Version != snapshotVersion || payload.Cutovers == nil || payload.Namespaces == nil {
		return ErrBadSnapshot
	}
	if c.cfg.MaxTenants > 0 && len(payload.Cutovers) > c.cfg.MaxTenants {
		return ErrBadSnapshot
	}

	namespaces := make(map[string]*snapshotNamespace, len(payload.Namespaces))
	for i := range payload.Namespaces {
		namespace := &payload.Namespaces[i]
		if strings.TrimSpace(namespace.Namespace) == "" {
			return ErrBadSnapshot
		}
		if _, exists := namespaces[namespace.Namespace]; exists {
			return ErrBadSnapshot
		}
		if namespace.Values == nil {
			return ErrBadSnapshot
		}
		if c.cfg.MaxKeysPerNamespace > 0 && len(namespace.Values) > c.cfg.MaxKeysPerNamespace {
			return ErrBadSnapshot
		}
		namespaces[namespace.Namespace] = namespace
	}

	tenants := make(map[string]struct{}, len(payload.Cutovers))
	for _, cutover := range payload.Cutovers {
		if strings.TrimSpace(cutover.CutoverID) == "" ||
			strings.TrimSpace(cutover.TenantID) == "" ||
			strings.TrimSpace(cutover.OldNamespace) == "" ||
			strings.TrimSpace(cutover.NewNamespace) == "" ||
			cutover.OldNamespace == cutover.NewNamespace ||
			cutover.RollbackDeadline.IsZero() ||
			!validGrayPercent(cutover.GrayPercent) {
			return ErrBadSnapshot
		}
		if _, exists := tenants[cutover.TenantID]; exists {
			return ErrBadSnapshot
		}
		tenants[cutover.TenantID] = struct{}{}
		if _, ok := namespaces[cutover.OldNamespace]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := namespaces[cutover.NewNamespace]; !ok {
			return ErrBadSnapshot
		}
		if !validTransition(cutover.Phase, cutover.WriteMode, cutover.RolledBack) {
			return ErrBadSnapshot
		}
		if err := validateDualStatus(cutover.Dual, cutover.DualAttempted); err != nil {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validTransition(phase, writeMode string, rolledBack bool) bool {
	switch phase {
	case PhaseShadowRead, PhaseGrayRead, PhaseFullRead:
		return writeMode == WriteModeDual && !rolledBack
	case PhaseCutOver:
		return writeMode == WriteModeSingleNew && !rolledBack
	case PhaseRolledBack:
		return writeMode == WriteModeSingleOld && rolledBack
	default:
		return false
	}
}

func validateDualStatus(status DualWriteStatus, attempted bool) error {
	if status.DualWrites < 0 {
		return ErrBadSnapshot
	}
	if status.Confirmed && status.FailedSide != "" {
		return ErrBadSnapshot
	}
	if status.Confirmed && (!status.LastOldWritten || !status.LastNewWritten) {
		return ErrBadSnapshot
	}
	if !attempted && (status.DualWrites != 0 || status.Confirmed) {
		return ErrBadSnapshot
	}
	if attempted && !status.Confirmed && status.FailedSide == "" {
		return ErrBadSnapshot
	}
	switch status.FailedSide {
	case "", "old", "new", "both":
	default:
		return ErrBadSnapshot
	}
	if status.FailedSide == "old" && status.LastOldWritten {
		return ErrBadSnapshot
	}
	if status.FailedSide == "new" && status.LastNewWritten {
		return ErrBadSnapshot
	}
	if status.FailedSide == "both" && (status.LastOldWritten || status.LastNewWritten) {
		return ErrBadSnapshot
	}
	return nil
}
