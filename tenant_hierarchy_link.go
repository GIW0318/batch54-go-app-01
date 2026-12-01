package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidTenantID  = errors.New("invalid tenant id")
	ErrTenantExists     = errors.New("tenant already registered")
	ErrTenantNotFound   = errors.New("tenant not found")
	ErrTenantLimit      = errors.New("tenant limit reached")
	ErrLinkExists       = errors.New("tenant already linked or pending")
	ErrNoPendingLink    = errors.New("tenant has no pending link request")
	ErrCycle            = errors.New("link would create a cycle")
	ErrChildLimit       = errors.New("direct child limit reached")
	ErrUnknownPolicyKey = errors.New("policy key not present in inherited snapshot")
	ErrOverrideLimit    = errors.New("local override limit reached")
	ErrPolicyLimit      = errors.New("policy key limit reached")
	ErrInvalidPolicy    = errors.New("invalid policy entry")
	ErrOverrideMissing  = errors.New("local override key missing from refreshed snapshot")
	ErrStateConflict    = errors.New("tenant state conflict")
	ErrBadSnapshot      = errors.New("malformed tenant snapshot")
)

// Tenant link lifecycle states.
const (
	TenantStateUnlinked = "unlinked"
	TenantStatePending  = "pending"
	TenantStateLinked   = "linked"
)

// TenantLinkConfig carries the hard limits of the hierarchy.
type TenantLinkConfig struct {
	MaxDirectChildren int
	MaxLocalOverrides int
	MaxTenants        int
	MaxPolicyKeys     int
}

// TenantNode is a registered tenant without its link edges.
type TenantNode struct {
	TenantID        string
	State           string
	ParentID        string
	SnapshotVersion int
}

// LinkRequest is one pending child-to-parent attach request.
type LinkRequest struct {
	TenantID    string
	ParentID    string
	State       string
	RequestedAt time.Time
}

// TenantLink is the current link view of one tenant.
type TenantLink struct {
	TenantID        string
	ParentID        string
	State           string
	SnapshotVersion int
	LocalOverrides  map[string]string
	ReadOnly        bool
}

// PolicyVersion is one published policy revision of a tenant.
type PolicyVersion struct {
	TenantID    string
	Version     int
	Policy      map[string]string
	PublishedAt time.Time
}

// PolicyView is the effective policy a tenant currently reads.
type PolicyView struct {
	TenantID string
	Version  int
	Policy   map[string]string
	ReadOnly bool
	Linked   bool
}

// TenantHierarchyLink owns tenants, parent links and frozen policy snapshots.
type TenantHierarchyLink struct {
	mu       sync.Mutex
	cfg      TenantLinkConfig
	now      time.Time
	tenants  map[string]*tenantRecord
	requests map[string]LinkRequest
	policies map[string][]PolicyVersion
}

const snapshotFormat = "gsb/batch54-go-app-tenant-07"
const snapshotSchemaVersion = 1

type tenantRecord struct {
	ID        string            `json:"id"`
	ParentID  string            `json:"parent_id,omitempty"`
	Detached  bool              `json:"detached,omitempty"`
	Snapshot  *frozenSnapshot   `json:"snapshot,omitempty"`
	Overrides map[string]string `json:"overrides,omitempty"`
}

type frozenSnapshot struct {
	Version int               `json:"version"`
	Policy  map[string]string `json:"policy"`
}

type snapshotDocument struct {
	Format        string                     `json:"format"`
	SchemaVersion int                        `json:"schema_version"`
	ExportedAt    time.Time                  `json:"exported_at"`
	Tenants       []*tenantRecord            `json:"tenants"`
	Requests      []LinkRequest              `json:"requests"`
	Policies      map[string][]PolicyVersion `json:"policies"`
}

// NewTenantHierarchyLink builds an empty hierarchy with the given limits.
func NewTenantHierarchyLink(cfg TenantLinkConfig) *TenantHierarchyLink {
	return &TenantHierarchyLink{
		cfg:      cfg,
		now:      time.Now(),
		tenants:  make(map[string]*tenantRecord),
		requests: make(map[string]LinkRequest),
		policies: make(map[string][]PolicyVersion),
	}
}

// Config returns the limits the hierarchy was built with.
func (h *TenantHierarchyLink) Config() TenantLinkConfig {
	return h.cfg
}

// SetNow moves the hierarchy clock used for link requests.
func (h *TenantHierarchyLink) SetNow(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = now
}

func (h *TenantHierarchyLink) initializeLocked() {
	if h.tenants == nil {
		h.tenants = make(map[string]*tenantRecord)
	}
	if h.requests == nil {
		h.requests = make(map[string]LinkRequest)
	}
	if h.policies == nil {
		h.policies = make(map[string][]PolicyVersion)
	}
	if h.now.IsZero() {
		h.now = time.Now()
	}
}

func (h *TenantHierarchyLink) currentTimeLocked() time.Time {
	if h.now.IsZero() {
		return time.Now()
	}
	return h.now
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func snapshotVersionOf(record *tenantRecord) int {
	if record == nil || record.Snapshot == nil {
		return 0
	}
	return record.Snapshot.Version
}

func (h *TenantHierarchyLink) tenantNodeLocked(record *tenantRecord) TenantNode {
	state := TenantStateUnlinked
	parentID := record.ParentID
	if _, pending := h.requests[record.ID]; pending {
		state = TenantStatePending
		if request := h.requests[record.ID]; request.ParentID != "" {
			parentID = request.ParentID
		}
	} else if record.ParentID != "" {
		state = TenantStateLinked
	}
	return TenantNode{
		TenantID:        record.ID,
		State:           state,
		ParentID:        parentID,
		SnapshotVersion: snapshotVersionOf(record),
	}
}

func (h *TenantHierarchyLink) tenantLinkLocked(record *tenantRecord) TenantLink {
	state := TenantStateUnlinked
	parentID := record.ParentID
	readOnly := record.Detached && record.ParentID == ""
	if request, pending := h.requests[record.ID]; pending {
		state = TenantStatePending
		parentID = request.ParentID
		readOnly = false
	} else if record.ParentID != "" {
		state = TenantStateLinked
		readOnly = false
	}
	return TenantLink{
		TenantID:        record.ID,
		ParentID:        parentID,
		State:           state,
		SnapshotVersion: snapshotVersionOf(record),
		LocalOverrides:  cloneStringMap(record.Overrides),
		ReadOnly:        readOnly,
	}
}

func (h *TenantHierarchyLink) latestPolicyLocked(tenantID string) (int, map[string]string) {
	versions := h.policies[tenantID]
	if len(versions) == 0 {
		return 0, map[string]string{}
	}
	latest := versions[len(versions)-1]
	return latest.Version, cloneStringMap(latest.Policy)
}

func (h *TenantHierarchyLink) wouldCycleLocked(tenantID, parentID string) bool {
	if tenantID == parentID {
		return true
	}
	visited := make(map[string]struct{})
	current := parentID
	for current != "" {
		if current == tenantID {
			return true
		}
		if _, seen := visited[current]; seen {
			return true
		}
		visited[current] = struct{}{}
		record := h.tenants[current]
		if record == nil {
			return false
		}
		current = record.ParentID
	}
	return false
}

func (h *TenantHierarchyLink) directChildCountLocked(parentID string) int {
	count := 0
	for _, record := range h.tenants {
		if record.ParentID == parentID {
			count++
		}
	}
	return count
}

// RegisterTenant adds one tenant in unlinked state.
func (h *TenantHierarchyLink) RegisterTenant(tenantID string) (TenantNode, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	if strings.TrimSpace(tenantID) == "" {
		return TenantNode{}, ErrInvalidTenantID
	}
	if _, exists := h.tenants[tenantID]; exists {
		return TenantNode{}, ErrTenantExists
	}
	if h.cfg.MaxTenants > 0 && len(h.tenants) >= h.cfg.MaxTenants {
		return TenantNode{}, ErrTenantLimit
	}

	record := &tenantRecord{
		ID:        tenantID,
		Overrides: make(map[string]string),
	}
	h.tenants[tenantID] = record
	return h.tenantNodeLocked(record), nil
}

// RequestLink opens a pending child-to-parent attach request.
func (h *TenantHierarchyLink) RequestLink(tenantID, parentID string) (LinkRequest, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	child, childExists := h.tenants[tenantID]
	_, parentExists := h.tenants[parentID]
	if !childExists || !parentExists {
		return LinkRequest{}, ErrTenantNotFound
	}
	if child.ParentID != "" {
		return LinkRequest{}, ErrLinkExists
	}
	if _, pending := h.requests[tenantID]; pending {
		return LinkRequest{}, ErrLinkExists
	}
	if h.wouldCycleLocked(tenantID, parentID) {
		return LinkRequest{}, ErrCycle
	}

	request := LinkRequest{
		TenantID:    tenantID,
		ParentID:    parentID,
		State:       TenantStatePending,
		RequestedAt: h.currentTimeLocked(),
	}
	h.requests[tenantID] = request
	return cloneLinkRequest(request), nil
}

// ApproveLink accepts or rejects a pending attach request.
func (h *TenantHierarchyLink) ApproveLink(tenantID string, approve bool) (TenantLink, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	record, exists := h.tenants[tenantID]
	if !exists {
		return TenantLink{}, ErrTenantNotFound
	}
	request, pending := h.requests[tenantID]
	if !pending {
		return TenantLink{}, ErrNoPendingLink
	}

	if !approve {
		delete(h.requests, tenantID)
		record.ParentID = ""
		return h.tenantLinkLocked(record), nil
	}

	if _, parentExists := h.tenants[request.ParentID]; !parentExists {
		return TenantLink{}, ErrTenantNotFound
	}
	if h.wouldCycleLocked(tenantID, request.ParentID) {
		return TenantLink{}, ErrCycle
	}
	if h.cfg.MaxDirectChildren > 0 && h.directChildCountLocked(request.ParentID) >= h.cfg.MaxDirectChildren {
		return TenantLink{}, ErrChildLimit
	}

	version, policy := h.latestPolicyLocked(request.ParentID)
	record.ParentID = request.ParentID
	record.Detached = false
	record.Snapshot = &frozenSnapshot{Version: version, Policy: policy}
	delete(h.requests, tenantID)
	return h.tenantLinkLocked(record), nil
}

// PublishPolicy creates the next monotonic policy version of one tenant.
func (h *TenantHierarchyLink) PublishPolicy(tenantID string, policy map[string]string) (PolicyVersion, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	if _, exists := h.tenants[tenantID]; !exists {
		return PolicyVersion{}, ErrTenantNotFound
	}
	if h.cfg.MaxPolicyKeys > 0 && len(policy) > h.cfg.MaxPolicyKeys {
		return PolicyVersion{}, ErrPolicyLimit
	}
	for key := range policy {
		if strings.TrimSpace(key) == "" {
			return PolicyVersion{}, ErrInvalidPolicy
		}
	}

	versions := h.policies[tenantID]
	version := PolicyVersion{
		TenantID:    tenantID,
		Version:     len(versions) + 1,
		Policy:      cloneStringMap(policy),
		PublishedAt: h.currentTimeLocked(),
	}
	h.policies[tenantID] = append(versions, version)
	return clonePolicyVersion(version), nil
}

// InheritedPolicy returns the policy the tenant currently reads.
func (h *TenantHierarchyLink) InheritedPolicy(tenantID string) (PolicyView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	record, exists := h.tenants[tenantID]
	if !exists {
		return PolicyView{}, ErrTenantNotFound
	}

	if record.ParentID != "" {
		return PolicyView{
			TenantID: tenantID,
			Version:  snapshotVersionOf(record),
			Policy:   h.effectiveSnapshotPolicyLocked(record),
			ReadOnly: false,
			Linked:   true,
		}, nil
	}

	if record.Detached && record.Snapshot != nil {
		return PolicyView{
			TenantID: tenantID,
			Version:  record.Snapshot.Version,
			Policy:   h.effectiveSnapshotPolicyLocked(record),
			ReadOnly: true,
			Linked:   false,
		}, nil
	}

	versions := h.policies[tenantID]
	if len(versions) > 0 {
		latest := versions[len(versions)-1]
		return PolicyView{
			TenantID: tenantID,
			Version:  latest.Version,
			Policy:   cloneStringMap(latest.Policy),
			ReadOnly: false,
			Linked:   false,
		}, nil
	}

	return PolicyView{
		TenantID: tenantID,
		Version:  0,
		Policy:   map[string]string{},
		ReadOnly: false,
		Linked:   false,
	}, nil
}

func (h *TenantHierarchyLink) effectiveSnapshotPolicyLocked(record *tenantRecord) map[string]string {
	effective := make(map[string]string)
	if record.Snapshot != nil {
		for key, value := range record.Snapshot.Policy {
			effective[key] = value
		}
	}
	for key, value := range record.Overrides {
		effective[key] = value
	}
	return effective
}

// RefreshSnapshot replaces the child snapshot with the parent's latest version.
func (h *TenantHierarchyLink) RefreshSnapshot(tenantID string) (TenantLink, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	record, exists := h.tenants[tenantID]
	if !exists {
		return TenantLink{}, ErrTenantNotFound
	}
	if record.ParentID == "" {
		return TenantLink{}, ErrStateConflict
	}
	if _, parentExists := h.tenants[record.ParentID]; !parentExists {
		return TenantLink{}, ErrTenantNotFound
	}

	version, policy := h.latestPolicyLocked(record.ParentID)
	for key := range record.Overrides {
		if _, present := policy[key]; !present {
			return TenantLink{}, fmt.Errorf("%w: override key %q is absent from version %d", ErrOverrideMissing, key, version)
		}
	}

	record.Snapshot = &frozenSnapshot{Version: version, Policy: policy}
	return h.tenantLinkLocked(record), nil
}

// SetLocalOverride records one child-local value on top of the snapshot.
func (h *TenantHierarchyLink) SetLocalOverride(tenantID, key, value string) (TenantLink, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	record, exists := h.tenants[tenantID]
	if !exists {
		return TenantLink{}, ErrTenantNotFound
	}
	if record.Snapshot == nil {
		return TenantLink{}, ErrUnknownPolicyKey
	}
	if _, exists := record.Snapshot.Policy[key]; !exists {
		return TenantLink{}, ErrUnknownPolicyKey
	}
	if _, alreadySet := record.Overrides[key]; !alreadySet && h.cfg.MaxLocalOverrides > 0 && len(record.Overrides) >= h.cfg.MaxLocalOverrides {
		return TenantLink{}, ErrOverrideLimit
	}
	if record.Overrides == nil {
		record.Overrides = make(map[string]string)
	}
	record.Overrides[key] = value
	return h.tenantLinkLocked(record), nil
}

// Unlink detaches a child and keeps its last snapshot as a read-only copy.
func (h *TenantHierarchyLink) Unlink(tenantID string) (TenantLink, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	record, exists := h.tenants[tenantID]
	if !exists {
		return TenantLink{}, ErrTenantNotFound
	}
	if _, pending := h.requests[tenantID]; pending || record.ParentID == "" {
		return TenantLink{}, ErrStateConflict
	}
	if record.Snapshot == nil {
		record.Snapshot = &frozenSnapshot{Version: 0, Policy: map[string]string{}}
	}

	record.ParentID = ""
	record.Detached = true
	return h.tenantLinkLocked(record), nil
}

// WouldCycle reports whether attaching tenantID under parentID would create a cycle.
func (h *TenantHierarchyLink) WouldCycle(tenantID, parentID string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	if _, ok := h.tenants[tenantID]; !ok {
		return false, ErrTenantNotFound
	}
	if _, ok := h.tenants[parentID]; !ok {
		return false, ErrTenantNotFound
	}
	return h.wouldCycleLocked(tenantID, parentID), nil
}

// Descendants lists every tenant below the given one, sorted by identifier.
func (h *TenantHierarchyLink) Descendants(tenantID string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	if _, exists := h.tenants[tenantID]; !exists {
		return nil
	}
	children := make(map[string][]string)
	for id, record := range h.tenants {
		if record.ParentID != "" {
			children[record.ParentID] = append(children[record.ParentID], id)
		}
	}

	descendants := make([]string, 0)
	visited := make(map[string]struct{})
	queue := []string{tenantID}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, childID := range children[current] {
			if _, seen := visited[childID]; seen {
				continue
			}
			visited[childID] = struct{}{}
			descendants = append(descendants, childID)
			queue = append(queue, childID)
		}
	}
	sort.Strings(descendants)
	return descendants
}

// TenantState returns the current link view of one tenant when it exists.
func (h *TenantHierarchyLink) TenantState(tenantID string) (TenantLink, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	record, exists := h.tenants[tenantID]
	if !exists {
		return TenantLink{}, false
	}
	return h.tenantLinkLocked(record), true
}

// Snapshot serialises tenants, links, policies and pending requests for recovery.
func (h *TenantHierarchyLink) Snapshot() ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	tenantIDs := make([]string, 0, len(h.tenants))
	for tenantID := range h.tenants {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)

	document := snapshotDocument{
		Format:        snapshotFormat,
		SchemaVersion: snapshotSchemaVersion,
		ExportedAt:    h.currentTimeLocked(),
		Tenants:       make([]*tenantRecord, 0, len(tenantIDs)),
		Requests:      make([]LinkRequest, 0, len(h.requests)),
		Policies:      make(map[string][]PolicyVersion, len(h.policies)),
	}
	for _, tenantID := range tenantIDs {
		record := h.tenants[tenantID]
		document.Tenants = append(document.Tenants, &tenantRecord{
			ID:        record.ID,
			ParentID:  record.ParentID,
			Detached:  record.Detached,
			Snapshot:  cloneFrozenSnapshot(record.Snapshot),
			Overrides: cloneStringMap(record.Overrides),
		})
	}

	for _, request := range h.requests {
		document.Requests = append(document.Requests, cloneLinkRequest(request))
	}
	sort.Slice(document.Requests, func(i, j int) bool {
		return document.Requests[i].TenantID < document.Requests[j].TenantID
	})

	for tenantID, versions := range h.policies {
		copied := make([]PolicyVersion, 0, len(versions))
		for _, version := range versions {
			copied = append(copied, clonePolicyVersion(version))
		}
		document.Policies[tenantID] = copied
	}

	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("marshal tenant snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the hierarchy content with a snapshot payload.
func (h *TenantHierarchyLink) Restore(data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeLocked()

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshotDocument(&document, h.cfg); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	tenants := make(map[string]*tenantRecord, len(document.Tenants))
	for _, stored := range document.Tenants {
		tenants[stored.ID] = &tenantRecord{
			ID:        stored.ID,
			ParentID:  stored.ParentID,
			Detached:  stored.Detached,
			Snapshot:  cloneFrozenSnapshot(stored.Snapshot),
			Overrides: cloneStringMap(stored.Overrides),
		}
	}
	requests := make(map[string]LinkRequest, len(document.Requests))
	for _, request := range document.Requests {
		requests[request.TenantID] = cloneLinkRequest(request)
	}
	policies := make(map[string][]PolicyVersion, len(document.Policies))
	for tenantID, versions := range document.Policies {
		copied := make([]PolicyVersion, 0, len(versions))
		for _, version := range versions {
			copied = append(copied, clonePolicyVersion(version))
		}
		policies[tenantID] = copied
	}

	h.tenants = tenants
	h.requests = requests
	h.policies = policies
	return nil
}

func cloneLinkRequest(request LinkRequest) LinkRequest {
	return LinkRequest{
		TenantID:    request.TenantID,
		ParentID:    request.ParentID,
		State:       request.State,
		RequestedAt: request.RequestedAt,
	}
}

func clonePolicyVersion(version PolicyVersion) PolicyVersion {
	return PolicyVersion{
		TenantID:    version.TenantID,
		Version:     version.Version,
		Policy:      cloneStringMap(version.Policy),
		PublishedAt: version.PublishedAt,
	}
}

func cloneFrozenSnapshot(snapshot *frozenSnapshot) *frozenSnapshot {
	if snapshot == nil {
		return nil
	}
	return &frozenSnapshot{Version: snapshot.Version, Policy: cloneStringMap(snapshot.Policy)}
}

func validateSnapshotDocument(document *snapshotDocument, cfg TenantLinkConfig) error {
	if document.Format != snapshotFormat {
		return errors.New("unsupported snapshot format")
	}
	if document.SchemaVersion != snapshotSchemaVersion {
		return errors.New("unsupported snapshot schema version")
	}
	if cfg.MaxTenants > 0 && len(document.Tenants) > cfg.MaxTenants {
		return errors.New("tenant count exceeds configured limit")
	}

	tenants := make(map[string]*tenantRecord, len(document.Tenants))
	for _, record := range document.Tenants {
		if record == nil || strings.TrimSpace(record.ID) == "" {
			return errors.New("snapshot contains an invalid tenant id")
		}
		if _, duplicate := tenants[record.ID]; duplicate {
			return fmt.Errorf("duplicate tenant %q", record.ID)
		}
		if record.Overrides == nil {
			record.Overrides = map[string]string{}
		}
		if cfg.MaxLocalOverrides > 0 && len(record.Overrides) > cfg.MaxLocalOverrides {
			return fmt.Errorf("override count for %q exceeds limit", record.ID)
		}
		if record.Snapshot != nil {
			if record.Snapshot.Version < 0 {
				return fmt.Errorf("negative snapshot version for %q", record.ID)
			}
			if record.Snapshot.Policy == nil {
				record.Snapshot.Policy = map[string]string{}
			}
			for key := range record.Overrides {
				if _, present := record.Snapshot.Policy[key]; !present {
					return fmt.Errorf("override %q is absent from snapshot of %q", key, record.ID)
				}
			}
		} else if len(record.Overrides) > 0 {
			return fmt.Errorf("overrides exist without snapshot for %q", record.ID)
		}
		tenants[record.ID] = record
	}

	childCounts := make(map[string]int)
	for _, record := range document.Tenants {
		if record.ParentID == "" {
			continue
		}
		parent, ok := tenants[record.ParentID]
		if !ok {
			return fmt.Errorf("tenant %q references unknown parent %q", record.ID, record.ParentID)
		}
		if parent.ID == record.ID {
			return fmt.Errorf("self link for tenant %q", record.ID)
		}
		childCounts[record.ParentID]++
	}
	for parentID, count := range childCounts {
		if cfg.MaxDirectChildren > 0 && count > cfg.MaxDirectChildren {
			return fmt.Errorf("direct child count for %q exceeds limit", parentID)
		}
	}

	for tenantID, record := range tenants {
		visited := make(map[string]struct{})
		current := record.ParentID
		for current != "" {
			if current == tenantID {
				return fmt.Errorf("cycle detected for tenant %q", tenantID)
			}
			if _, seen := visited[current]; seen {
				return errors.New("cycle detected in parent graph")
			}
			visited[current] = struct{}{}
			parent := tenants[current]
			if parent == nil {
				return fmt.Errorf("tenant %q references unknown parent %q", current, current)
			}
			current = parent.ParentID
		}
	}

	requestChildren := make(map[string]struct{})
	for _, request := range document.Requests {
		if strings.TrimSpace(request.TenantID) == "" || strings.TrimSpace(request.ParentID) == "" {
			return errors.New("snapshot contains an invalid link request")
		}
		if request.State != TenantStatePending {
			return fmt.Errorf("request for %q has invalid state %q", request.TenantID, request.State)
		}
		if request.RequestedAt.IsZero() {
			return fmt.Errorf("request for %q is missing requested time", request.TenantID)
		}
		if _, ok := tenants[request.TenantID]; !ok {
			return fmt.Errorf("request references unknown tenant %q", request.TenantID)
		}
		if _, ok := tenants[request.ParentID]; !ok {
			return fmt.Errorf("request references unknown parent %q", request.ParentID)
		}
		if _, duplicate := requestChildren[request.TenantID]; duplicate {
			return fmt.Errorf("duplicate pending request for tenant %q", request.TenantID)
		}
		requestChildren[request.TenantID] = struct{}{}
	}

	for tenantID, versions := range document.Policies {
		if _, ok := tenants[tenantID]; !ok {
			return fmt.Errorf("policy versions reference unknown tenant %q", tenantID)
		}
		seenVersions := make(map[int]struct{})
		for index, version := range versions {
			if version.TenantID != tenantID {
				return fmt.Errorf("policy version owner mismatch for %q", tenantID)
			}
			if version.Version != index+1 {
				return fmt.Errorf("policy versions for %q are not monotonic", tenantID)
			}
			if _, duplicate := seenVersions[version.Version]; duplicate {
				return fmt.Errorf("duplicate policy version %d for %q", version.Version, tenantID)
			}
			seenVersions[version.Version] = struct{}{}
			if version.Policy == nil {
				version.Policy = map[string]string{}
			}
			if cfg.MaxPolicyKeys > 0 && len(version.Policy) > cfg.MaxPolicyKeys {
				return fmt.Errorf("policy key count for %q exceeds limit", tenantID)
			}
			for key := range version.Policy {
				if strings.TrimSpace(key) == "" {
					return fmt.Errorf("policy for %q contains an invalid key", tenantID)
				}
			}
		}
	}

	return nil
}
