package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPlan         = errors.New("invalid split plan")
	ErrPlanExists          = errors.New("split plan already exists")
	ErrPlanNotFound        = errors.New("split plan not found")
	ErrInvalidResource     = errors.New("invalid resource")
	ErrResourceExists      = errors.New("resource already registered")
	ErrResourceLimit       = errors.New("resource limit reached")
	ErrResourceNotFound    = errors.New("resource not registered")
	ErrInvalidSide         = errors.New("invalid split side")
	ErrResourceMapped      = errors.New("resource already owned by the other side")
	ErrSharedResource      = errors.New("shared resource cannot be owned by both sides")
	ErrStateConflict       = errors.New("plan state conflict")
	ErrSourceFrozen        = errors.New("source tenant is read-only")
	ErrBatchLimit          = errors.New("copy batch limit reached")
	ErrBatchConflict       = errors.New("copy batch already recorded with different resources")
	ErrDigestMismatch      = errors.New("copy digest mismatch")
	ErrResourceCopied      = errors.New("resource already copied by another batch")
	ErrVerificationPending = errors.New("copy verification incomplete")
	ErrCopyMismatch        = errors.New("copy count or digest mismatch")
	ErrBadSnapshot         = errors.New("malformed split snapshot")
)

// Split plan states.
const (
	PlanStateDraft     = "draft"
	PlanStateMapping   = "mapping"
	PlanStateFrozen    = "frozen"
	PlanStateCopying   = "copying"
	PlanStateVerifying = "verifying"
	PlanStateCutover   = "cutover"
	PlanStateSealed    = "source_sealed"
)

// Ownership sides.
const (
	SideLeft  = "left"
	SideRight = "right"
)

// Resource kinds that cannot be owned by both sides.
const (
	KindFile       = "file"
	KindCredential = "credential"
	KindDomain     = "domain"
	KindQuota      = "quota"
)

const snapshotVersion = 1

// SplitConfig carries the hard limits of the split.
type SplitConfig struct {
	MaxResources int
	MaxBatches   int
	MaxPerBatch  int
}

// SplitPlan is one offline tenant split.
type SplitPlan struct {
	PlanID         string
	SourceTenant   string
	LeftTenant     string
	RightTenant    string
	State          string
	ResourceCount  int
	AcceptedWrites int
	RejectedWrites int
	FrozenAt       time.Time
	SealedAt       time.Time
	Held           []string
}

// ResourceMapping is the exclusive ownership of one resource.
type ResourceMapping struct {
	PlanID     string
	ResourceID string
	Kind       string
	Side       string
}

// MappingReport describes which resources still lack an owner.
type MappingReport struct {
	PlanID          string
	Total           int
	Mapped          int
	Unowned         []string
	SharedConflicts []string
	Complete        bool
}

// BatchResult is the outcome of one idempotent copy batch.
type BatchResult struct {
	PlanID     string
	Side       string
	BatchIndex int
	Resources  []string
	Replayed   bool
	Copied     int
	Digest     string
}

// CopyVerification is the count and digest audit before sealing.
type CopyVerification struct {
	PlanID     string
	Total      int
	LeftCount  int
	RightCount int
	Matched    bool
	Missing    []string
	Conflicts  []string
}

// ArchiveItem is one resource visible in the sealed tenant archive.
type ArchiveItem struct {
	ResourceID string
	Kind       string
	Side       string
}

type resourceRecord struct {
	ID   string
	Kind string
}

type batchKey struct {
	Side  string
	Index int
}

type batchRecord struct {
	Side      string
	Index     int
	Resources []string
	Digests   map[string]string
	Digest    string
}

type copyRecord struct {
	ResourceID string
	Side       string
	BatchIndex int
	Digest     string
}

type planRecord struct {
	Plan      SplitPlan
	Resources map[string]resourceRecord
	Mappings  map[string]ResourceMapping
	Batches   map[batchKey]*batchRecord
	Copies    map[string]copyRecord
}

type snapshotEnvelope struct {
	Version int               `json:"version"`
	Plans   []snapshotPlanDTO `json:"plans"`
}

type snapshotPlanDTO struct {
	Plan      SplitPlan         `json:"plan"`
	Resources []resourceDTO     `json:"resources"`
	Mappings  []ResourceMapping `json:"mappings"`
	Batches   []batchDTO        `json:"batches"`
	Copies    []copyDTO         `json:"copies"`
}

type resourceDTO struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type batchDTO struct {
	Side      string            `json:"side"`
	Index     int               `json:"index"`
	Resources []string          `json:"resources"`
	Digests   map[string]string `json:"digests"`
	Digest    string            `json:"digest"`
}

type copyDTO struct {
	ResourceID string `json:"resource_id"`
	Side       string `json:"side"`
	BatchIndex int    `json:"batch_index"`
	Digest     string `json:"digest"`
}

// TenantSplitOffline owns offline split plans, mappings and copy batches.
type TenantSplitOffline struct {
	mu    sync.Mutex
	cfg   SplitConfig
	clock func() time.Time
	plans map[string]*planRecord
}

// NewTenantSplitOffline builds an empty split service with the given limits.
func NewTenantSplitOffline(cfg SplitConfig) *TenantSplitOffline {
	return &TenantSplitOffline{
		cfg:   cfg,
		clock: time.Now,
		plans: make(map[string]*planRecord),
	}
}

// Config returns the limits the service was built with.
func (s *TenantSplitOffline) Config() SplitConfig {
	return s.cfg
}

// SetNow sets the clock used for freeze and seal timestamps.
func (s *TenantSplitOffline) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = func() time.Time { return now }
}

func (s *TenantSplitOffline) currentTime() time.Time {
	if s.clock == nil {
		return time.Now()
	}
	return s.clock()
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validSide(side string) bool {
	return side == SideLeft || side == SideRight
}

func isSharedKind(kind string) bool {
	switch kind {
	case KindCredential, KindDomain, KindQuota:
		return true
	default:
		return false
	}
}

func knownPlanState(state string) bool {
	switch state {
	case PlanStateDraft, PlanStateMapping, PlanStateFrozen, PlanStateCopying,
		PlanStateVerifying, PlanStateCutover, PlanStateSealed:
		return true
	default:
		return false
	}
}

func sourceReadOnlyState(state string) bool {
	switch state {
	case PlanStateFrozen, PlanStateCopying, PlanStateVerifying, PlanStateCutover, PlanStateSealed:
		return true
	default:
		return false
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func clonePlan(plan SplitPlan) SplitPlan {
	plan.Held = cloneStrings(plan.Held)
	return plan
}

func canonicalResourceIDs(resources []string) []string {
	seen := make(map[string]struct{}, len(resources))
	canonical := make([]string, 0, len(resources))
	for _, resourceID := range resources {
		if _, exists := seen[resourceID]; exists {
			continue
		}
		seen[resourceID] = struct{}{}
		canonical = append(canonical, resourceID)
	}
	sort.Strings(canonical)
	return canonical
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func batchDigest(side string, batchIndex int, resources []string, digests map[string]string) string {
	parts := make([]string, 0, len(resources))
	for _, resourceID := range resources {
		parts = append(parts, resourceID+"="+digests[resourceID])
	}
	payload := side + "\x00" + strconv.Itoa(batchIndex) + "\x00" + strings.Join(parts, "\n")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func (s *TenantSplitOffline) planLocked(planID string) (*planRecord, error) {
	plan, exists := s.plans[planID]
	if !exists {
		return nil, ErrPlanNotFound
	}
	return plan, nil
}

func nextBatchIndex(plan *planRecord, side string) int {
	nextIndex := 0
	for key := range plan.Batches {
		if key.Side != side {
			continue
		}
		if key.Index >= nextIndex {
			nextIndex = key.Index + 1
		}
	}
	return nextIndex
}

func batchResultFromRecord(planID string, batch *batchRecord, replayed bool, copied int) BatchResult {
	return BatchResult{
		PlanID:     planID,
		Side:       batch.Side,
		BatchIndex: batch.Index,
		Resources:  cloneStrings(batch.Resources),
		Replayed:   replayed,
		Copied:     copied,
		Digest:     batch.Digest,
	}
}

// CreatePlan starts a split plan for a source tenant and two targets.
func (s *TenantSplitOffline) CreatePlan(planID, sourceTenant, leftTenant, rightTenant string) (SplitPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlank(planID) || isBlank(sourceTenant) || isBlank(leftTenant) || isBlank(rightTenant) ||
		sourceTenant == leftTenant || sourceTenant == rightTenant || leftTenant == rightTenant {
		return SplitPlan{}, ErrInvalidPlan
	}
	if _, exists := s.plans[planID]; exists {
		return SplitPlan{}, ErrPlanExists
	}

	plan := SplitPlan{
		PlanID:       planID,
		SourceTenant: sourceTenant,
		LeftTenant:   leftTenant,
		RightTenant:  rightTenant,
		State:        PlanStateDraft,
	}
	record := &planRecord{
		Plan:      plan,
		Resources: make(map[string]resourceRecord),
		Mappings:  make(map[string]ResourceMapping),
		Batches:   make(map[batchKey]*batchRecord),
		Copies:    make(map[string]copyRecord),
	}
	s.plans[planID] = record
	return clonePlan(record.Plan), nil
}

// RegisterResource records one resource of the source tenant inventory.
func (s *TenantSplitOffline) RegisterResource(planID, resourceID, kind string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return err
	}
	if isBlank(resourceID) || isBlank(kind) {
		return ErrInvalidResource
	}
	if plan.Plan.State != PlanStateDraft && plan.Plan.State != PlanStateMapping {
		return ErrStateConflict
	}
	if _, exists := plan.Resources[resourceID]; exists {
		return ErrResourceExists
	}
	if s.cfg.MaxResources > 0 && len(plan.Resources) >= s.cfg.MaxResources {
		return ErrResourceLimit
	}

	plan.Resources[resourceID] = resourceRecord{ID: resourceID, Kind: kind}
	plan.Plan.ResourceCount = len(plan.Resources)
	return nil
}

// MapResource assigns one registered resource to a single side.
func (s *TenantSplitOffline) MapResource(planID, resourceID, side string) (ResourceMapping, error) {
	if !validSide(side) {
		return ResourceMapping{}, ErrInvalidSide
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return ResourceMapping{}, err
	}
	if plan.Plan.State != PlanStateDraft && plan.Plan.State != PlanStateMapping {
		return ResourceMapping{}, ErrStateConflict
	}

	resource, exists := plan.Resources[resourceID]
	if !exists {
		return ResourceMapping{}, ErrResourceNotFound
	}
	if existing, exists := plan.Mappings[resourceID]; exists {
		if existing.Side == side {
			return existing, nil
		}
		if isSharedKind(resource.Kind) {
			return ResourceMapping{}, ErrSharedResource
		}
		return ResourceMapping{}, ErrResourceMapped
	}

	mapping := ResourceMapping{
		PlanID:     planID,
		ResourceID: resourceID,
		Kind:       resource.Kind,
		Side:       side,
	}
	plan.Mappings[resourceID] = mapping
	return mapping, nil
}

// ValidateMapping reports unowned resources and advances the plan to mapping.
func (s *TenantSplitOffline) ValidateMapping(planID string) (MappingReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return MappingReport{}, err
	}
	if plan.Plan.State != PlanStateDraft && plan.Plan.State != PlanStateMapping {
		return MappingReport{}, ErrStateConflict
	}

	resourceIDs := make([]string, 0, len(plan.Resources))
	for resourceID := range plan.Resources {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)

	report := MappingReport{
		PlanID:          planID,
		Total:           len(resourceIDs),
		Unowned:         make([]string, 0),
		SharedConflicts: make([]string, 0),
	}
	for _, resourceID := range resourceIDs {
		if _, mapped := plan.Mappings[resourceID]; mapped {
			report.Mapped++
			continue
		}
		report.Unowned = append(report.Unowned, resourceID)
	}
	report.Complete = len(report.Unowned) == 0 && len(report.SharedConflicts) == 0

	plan.Plan.State = PlanStateMapping
	return report, nil
}

// Freeze makes the source tenant read-only and freezes the ownership table.
func (s *TenantSplitOffline) Freeze(planID string) (SplitPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return SplitPlan{}, err
	}
	if plan.Plan.State != PlanStateMapping || len(plan.Mappings) == 0 {
		return clonePlan(plan.Plan), ErrStateConflict
	}

	plan.Plan.State = PlanStateFrozen
	plan.Plan.FrozenAt = s.currentTime()
	return clonePlan(plan.Plan), nil
}

// SourceWrite reports a write attempt against the source tenant.
func (s *TenantSplitOffline) SourceWrite(planID, resourceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return err
	}
	if sourceReadOnlyState(plan.Plan.State) {
		plan.Plan.RejectedWrites++
		return ErrSourceFrozen
	}

	plan.Plan.AcceptedWrites++
	return nil
}

// BeginCopy moves a frozen plan into batch copying.
func (s *TenantSplitOffline) BeginCopy(planID string) (SplitPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return SplitPlan{}, err
	}
	if plan.Plan.State != PlanStateFrozen {
		return clonePlan(plan.Plan), ErrStateConflict
	}

	plan.Plan.State = PlanStateCopying
	return clonePlan(plan.Plan), nil
}

// CopyBatch records one idempotent copy batch for one side.
func (s *TenantSplitOffline) CopyBatch(planID, side string, batchIndex int, resources []string, digests map[string]string) (BatchResult, error) {
	if !validSide(side) {
		return BatchResult{}, ErrInvalidSide
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return BatchResult{}, err
	}
	if plan.Plan.State != PlanStateCopying {
		return BatchResult{}, ErrStateConflict
	}
	if batchIndex < 0 {
		return BatchResult{}, ErrBatchConflict
	}
	if s.cfg.MaxPerBatch > 0 && len(resources) > s.cfg.MaxPerBatch {
		return BatchResult{}, ErrBatchLimit
	}

	canonicalResources := canonicalResourceIDs(resources)
	key := batchKey{Side: side, Index: batchIndex}

	if existing, exists := plan.Batches[key]; exists {
		if !equalStringSlices(existing.Resources, canonicalResources) {
			return BatchResult{}, ErrBatchConflict
		}
		for _, resourceID := range existing.Resources {
			digest, provided := digests[resourceID]
			if !provided || digest != existing.Digests[resourceID] {
				return BatchResult{}, ErrDigestMismatch
			}
		}
		return batchResultFromRecord(planID, existing, true, 0), nil
	}

	expectedIndex := nextBatchIndex(plan, side)
	if batchIndex != expectedIndex {
		return BatchResult{}, ErrBatchConflict
	}
	if s.cfg.MaxBatches > 0 && expectedIndex >= s.cfg.MaxBatches {
		return BatchResult{}, ErrBatchLimit
	}

	for _, resourceID := range canonicalResources {
		if _, exists := plan.Resources[resourceID]; !exists {
			return BatchResult{}, ErrResourceNotFound
		}
		mapping, exists := plan.Mappings[resourceID]
		if !exists || mapping.Side != side {
			return BatchResult{}, ErrResourceMapped
		}
		if _, copied := plan.Copies[resourceID]; copied {
			return BatchResult{}, ErrResourceCopied
		}
		if _, exists := digests[resourceID]; !exists {
			return BatchResult{}, ErrDigestMismatch
		}
	}

	recordDigests := cloneStringMap(digests)
	batchDigestValue := batchDigest(side, batchIndex, canonicalResources, recordDigests)
	batch := &batchRecord{
		Side:      side,
		Index:     batchIndex,
		Resources: cloneStrings(canonicalResources),
		Digests:   recordDigests,
		Digest:    batchDigestValue,
	}
	plan.Batches[key] = batch

	for _, resourceID := range canonicalResources {
		plan.Copies[resourceID] = copyRecord{
			ResourceID: resourceID,
			Side:       side,
			BatchIndex: batchIndex,
			Digest:     recordDigests[resourceID],
		}
	}

	return batchResultFromRecord(planID, batch, false, len(canonicalResources)), nil
}

func buildCopyVerification(plan *planRecord) CopyVerification {
	report := CopyVerification{
		PlanID:    plan.Plan.PlanID,
		Missing:   make([]string, 0),
		Conflicts: make([]string, 0),
	}

	resourceIDs := make([]string, 0, len(plan.Mappings))
	for resourceID := range plan.Mappings {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)
	report.Total = len(resourceIDs)

	for _, resourceID := range resourceIDs {
		mapping := plan.Mappings[resourceID]
		copy, exists := plan.Copies[resourceID]
		if !exists {
			report.Missing = append(report.Missing, resourceID)
			continue
		}

		batch, batchExists := plan.Batches[batchKey{Side: copy.Side, Index: copy.BatchIndex}]
		if copy.Side != mapping.Side || !batchExists || batch.Digests[resourceID] != copy.Digest {
			report.Conflicts = append(report.Conflicts, resourceID)
			continue
		}

		if mapping.Side == SideLeft {
			report.LeftCount++
		} else {
			report.RightCount++
		}
	}
	return report
}

// VerifyCopies audits batch counts and digests before cutover.
func (s *TenantSplitOffline) VerifyCopies(planID string) (CopyVerification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return CopyVerification{}, err
	}
	if plan.Plan.State != PlanStateCopying && plan.Plan.State != PlanStateVerifying {
		return CopyVerification{}, ErrStateConflict
	}

	report := buildCopyVerification(plan)
	if len(report.Missing) > 0 {
		plan.Plan.State = PlanStateCopying
		return report, ErrVerificationPending
	}
	if len(report.Conflicts) > 0 {
		plan.Plan.State = PlanStateCopying
		return report, ErrCopyMismatch
	}

	report.Matched = true
	plan.Plan.State = PlanStateVerifying
	return report, nil
}

// Seal seals the source tenant and moves unowned resources to the held list.
func (s *TenantSplitOffline) Seal(planID string) (SplitPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return SplitPlan{}, err
	}
	if plan.Plan.State != PlanStateVerifying {
		return clonePlan(plan.Plan), ErrStateConflict
	}

	held := make([]string, 0)
	for resourceID := range plan.Resources {
		if _, mapped := plan.Mappings[resourceID]; !mapped {
			held = append(held, resourceID)
		}
	}
	sort.Strings(held)

	plan.Plan.Held = held
	plan.Plan.State = PlanStateSealed
	plan.Plan.SealedAt = s.currentTime()
	return clonePlan(plan.Plan), nil
}

// AssignHeld assigns one held resource to one side after sealing.
func (s *TenantSplitOffline) AssignHeld(planID, resourceID, side string) (ResourceMapping, error) {
	if !validSide(side) {
		return ResourceMapping{}, ErrInvalidSide
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return ResourceMapping{}, err
	}
	if plan.Plan.State != PlanStateSealed {
		return ResourceMapping{}, ErrStateConflict
	}
	resource, exists := plan.Resources[resourceID]
	if !exists {
		return ResourceMapping{}, ErrResourceNotFound
	}
	if mapping, exists := plan.Mappings[resourceID]; exists {
		if mapping.Side == side {
			return mapping, nil
		}
		return ResourceMapping{}, ErrResourceMapped
	}

	held := false
	for _, heldID := range plan.Plan.Held {
		if heldID == resourceID {
			held = true
			break
		}
	}
	if !held {
		return ResourceMapping{}, ErrResourceNotFound
	}

	mapping := ResourceMapping{
		PlanID:     planID,
		ResourceID: resourceID,
		Kind:       resource.Kind,
		Side:       side,
	}
	plan.Mappings[resourceID] = mapping

	remainingHeld := make([]string, 0, len(plan.Plan.Held)-1)
	for _, heldID := range plan.Plan.Held {
		if heldID != resourceID {
			remainingHeld = append(remainingHeld, heldID)
		}
	}
	plan.Plan.Held = remainingHeld
	return mapping, nil
}

// ArchiveView returns the sealed archive of one side.
func (s *TenantSplitOffline) ArchiveView(planID, side string) ([]ArchiveItem, error) {
	if !validSide(side) {
		return nil, ErrInvalidSide
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	plan, err := s.planLocked(planID)
	if err != nil {
		return nil, err
	}
	if plan.Plan.State != PlanStateSealed {
		return nil, ErrStateConflict
	}

	items := make([]ArchiveItem, 0, len(plan.Mappings))
	for _, mapping := range plan.Mappings {
		if mapping.Side != side {
			continue
		}
		items = append(items, ArchiveItem{
			ResourceID: mapping.ResourceID,
			Kind:       mapping.Kind,
			Side:       mapping.Side,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].ResourceID < items[j].ResourceID
	})
	return items, nil
}

// PlanState returns one plan by identifier.
func (s *TenantSplitOffline) PlanState(planID string) (SplitPlan, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, exists := s.plans[planID]
	if !exists {
		return SplitPlan{}, false
	}
	return clonePlan(plan.Plan), true
}

// HeldResources returns the held resources of one plan.
func (s *TenantSplitOffline) HeldResources(planID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, exists := s.plans[planID]
	if !exists {
		return nil
	}
	return cloneStrings(plan.Plan.Held)
}

// Snapshot serialises plans, mappings, batches and held resources.
func (s *TenantSplitOffline) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	planIDs := make([]string, 0, len(s.plans))
	for planID := range s.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)

	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		Plans:   make([]snapshotPlanDTO, 0, len(planIDs)),
	}
	for _, planID := range planIDs {
		plan := s.plans[planID]
		dto := snapshotPlanDTO{Plan: clonePlan(plan.Plan)}

		resourceIDs := make([]string, 0, len(plan.Resources))
		for resourceID := range plan.Resources {
			resourceIDs = append(resourceIDs, resourceID)
		}
		sort.Strings(resourceIDs)
		for _, resourceID := range resourceIDs {
			resource := plan.Resources[resourceID]
			dto.Resources = append(dto.Resources, resourceDTO{ID: resource.ID, Kind: resource.Kind})
		}

		mappingIDs := make([]string, 0, len(plan.Mappings))
		for resourceID := range plan.Mappings {
			mappingIDs = append(mappingIDs, resourceID)
		}
		sort.Strings(mappingIDs)
		for _, resourceID := range mappingIDs {
			dto.Mappings = append(dto.Mappings, plan.Mappings[resourceID])
		}

		batchKeys := make([]batchKey, 0, len(plan.Batches))
		for key := range plan.Batches {
			batchKeys = append(batchKeys, key)
		}
		sort.Slice(batchKeys, func(i, j int) bool {
			if batchKeys[i].Side != batchKeys[j].Side {
				return batchKeys[i].Side < batchKeys[j].Side
			}
			return batchKeys[i].Index < batchKeys[j].Index
		})
		for _, key := range batchKeys {
			batch := plan.Batches[key]
			dto.Batches = append(dto.Batches, batchDTO{
				Side:      batch.Side,
				Index:     batch.Index,
				Resources: cloneStrings(batch.Resources),
				Digests:   cloneStringMap(batch.Digests),
				Digest:    batch.Digest,
			})
		}

		copyIDs := make([]string, 0, len(plan.Copies))
		for resourceID := range plan.Copies {
			copyIDs = append(copyIDs, resourceID)
		}
		sort.Strings(copyIDs)
		for _, resourceID := range copyIDs {
			copy := plan.Copies[resourceID]
			dto.Copies = append(dto.Copies, copyDTO{
				ResourceID: copy.ResourceID,
				Side:       copy.Side,
				BatchIndex: copy.BatchIndex,
				Digest:     copy.Digest,
			})
		}

		envelope.Plans = append(envelope.Plans, dto)
	}

	return json.Marshal(envelope)
}

func decodeSnapshotPlan(dto snapshotPlanDTO) (*planRecord, bool) {
	plan := dto.Plan
	if isBlank(plan.PlanID) || isBlank(plan.SourceTenant) || isBlank(plan.LeftTenant) || isBlank(plan.RightTenant) ||
		!knownPlanState(plan.State) || plan.ResourceCount != len(dto.Resources) ||
		plan.AcceptedWrites < 0 || plan.RejectedWrites < 0 {
		return nil, false
	}
	if sourceReadOnlyState(plan.State) && plan.FrozenAt.IsZero() {
		return nil, false
	}
	if plan.State == PlanStateSealed && plan.SealedAt.IsZero() {
		return nil, false
	}

	resources := make(map[string]resourceRecord, len(dto.Resources))
	for _, item := range dto.Resources {
		if isBlank(item.ID) || isBlank(item.Kind) {
			return nil, false
		}
		if _, exists := resources[item.ID]; exists {
			return nil, false
		}
		resources[item.ID] = resourceRecord{ID: item.ID, Kind: item.Kind}
	}

	mappings := make(map[string]ResourceMapping, len(dto.Mappings))
	for _, mapping := range dto.Mappings {
		if mapping.PlanID != plan.PlanID || isBlank(mapping.ResourceID) || !validSide(mapping.Side) {
			return nil, false
		}
		resource, exists := resources[mapping.ResourceID]
		if !exists || resource.Kind != mapping.Kind {
			return nil, false
		}
		if _, exists := mappings[mapping.ResourceID]; exists {
			return nil, false
		}
		mappings[mapping.ResourceID] = mapping
	}

	held := canonicalResourceIDs(plan.Held)
	for _, resourceID := range held {
		if _, exists := resources[resourceID]; !exists {
			return nil, false
		}
		if _, mapped := mappings[resourceID]; mapped {
			return nil, false
		}
	}
	plan.Held = held

	batches := make(map[batchKey]*batchRecord, len(dto.Batches))
	for _, item := range dto.Batches {
		if !validSide(item.Side) || item.Index < 0 || item.Digest == "" {
			return nil, false
		}
		resourceIDs := canonicalResourceIDs(item.Resources)
		digests := cloneStringMap(item.Digests)
		if len(digests) != len(resourceIDs) {
			return nil, false
		}
		for _, resourceID := range resourceIDs {
			if _, exists := digests[resourceID]; !exists {
				return nil, false
			}
			mapping, exists := mappings[resourceID]
			if !exists || mapping.Side != item.Side {
				return nil, false
			}
		}
		if batchDigest(item.Side, item.Index, resourceIDs, digests) != item.Digest {
			return nil, false
		}

		key := batchKey{Side: item.Side, Index: item.Index}
		if _, exists := batches[key]; exists {
			return nil, false
		}
		batches[key] = &batchRecord{
			Side:      item.Side,
			Index:     item.Index,
			Resources: resourceIDs,
			Digests:   digests,
			Digest:    item.Digest,
		}
	}
	for _, side := range []string{SideLeft, SideRight} {
		batchCount := 0
		for key := range batches {
			if key.Side == side {
				batchCount++
			}
		}
		for index := 0; index < batchCount; index++ {
			if _, exists := batches[batchKey{Side: side, Index: index}]; !exists {
				return nil, false
			}
		}
	}

	copies := make(map[string]copyRecord, len(dto.Copies))
	for _, item := range dto.Copies {
		if isBlank(item.ResourceID) || !validSide(item.Side) || item.BatchIndex < 0 || item.Digest == "" {
			return nil, false
		}
		mapping, exists := mappings[item.ResourceID]
		if !exists || mapping.Side != item.Side {
			return nil, false
		}
		batch, exists := batches[batchKey{Side: item.Side, Index: item.BatchIndex}]
		if !exists || batch.Digests[item.ResourceID] != item.Digest {
			return nil, false
		}
		if _, exists := copies[item.ResourceID]; exists {
			return nil, false
		}
		copies[item.ResourceID] = copyRecord{
			ResourceID: item.ResourceID,
			Side:       item.Side,
			BatchIndex: item.BatchIndex,
			Digest:     item.Digest,
		}
	}
	for _, batch := range batches {
		for _, resourceID := range batch.Resources {
			copy, exists := copies[resourceID]
			if !exists || copy.Side != batch.Side || copy.BatchIndex != batch.Index || copy.Digest != batch.Digests[resourceID] {
				return nil, false
			}
		}
	}

	return &planRecord{
		Plan:      plan,
		Resources: resources,
		Mappings:  mappings,
		Batches:   batches,
		Copies:    copies,
	}, true
}

// Restore replaces the service content with a snapshot payload.
func (s *TenantSplitOffline) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restoredPlans := make(map[string]*planRecord, len(envelope.Plans))
	for _, dto := range envelope.Plans {
		plan, ok := decodeSnapshotPlan(dto)
		if !ok {
			return ErrBadSnapshot
		}
		planID := plan.Plan.PlanID
		if _, exists := restoredPlans[planID]; exists {
			return ErrBadSnapshot
		}
		restoredPlans[planID] = plan
	}

	s.mu.Lock()
	s.plans = restoredPlans
	s.mu.Unlock()
	return nil
}
