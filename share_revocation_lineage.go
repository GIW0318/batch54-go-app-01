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
	ErrInvalidRoot        = errors.New("invalid share root")
	ErrRootExists         = errors.New("share root already registered")
	ErrRootNotFound       = errors.New("share root not found")
	ErrRootSealed         = errors.New("share root is sealed")
	ErrInvalidCredential  = errors.New("invalid credential")
	ErrCredentialExists   = errors.New("credential already registered")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrParentNotFound     = errors.New("parent credential not found in the same lineage")
	ErrInvalidKind        = errors.New("invalid derivation kind")
	ErrInvalidLifetime    = errors.New("invalid credential lifetime")
	ErrDepthLimit         = errors.New("derivation depth limit reached")
	ErrCredentialLimit    = errors.New("credential limit reached")
	ErrLayerNotReady      = errors.New("no revocable layer remains")
	ErrStateConflict      = errors.New("lineage state conflict")
	ErrBadSnapshot        = errors.New("malformed lineage snapshot")
)

// Root share states.
const (
	RootStateActive  = "share_active"
	RootStateSealed  = "share_sealed"
	RootStateRevoked = "share_revoked"
)

// Derived credential states.
const (
	CredentialStateAvailable = "credential_available"
	CredentialStatePending   = "credential_pending"
	CredentialStateRevoked   = "credential_revoked"
	CredentialStateConverged = "credential_converged"
)

// Supported derivation kinds.
const (
	KindDownload = "download"
	KindPreview  = "preview"
	KindSubShare = "subshare"
	KindToken    = "token"
)

const (
	defaultMaxDepth       = 5
	defaultMaxCredentials = 10_000
	snapshotFormatVersion = 1
)

// LineageConfig carries the hard limits of one lineage book.
type LineageConfig struct {
	MaxDepth       int
	MaxCredentials int
}

// DerivationNode is one root share or derived credential.
type DerivationNode struct {
	CredentialID string
	ParentID     string
	RootID       string
	Kind         string
	Depth        int
	Revocable    bool
	State        string
	CreatedAt    time.Duration
	ConvergeAt   time.Duration
}

// LayerRevocation reports one revocation layer.
type LayerRevocation struct {
	RootID  string
	Depth   int
	Revoked []string
	Pending []string
}

// LineageReport is the closure state of one share lineage.
type LineageReport struct {
	RootID    string
	RootState string
	Closed    bool
	Revoked   []string
	Pending   []string
}

type snapshotData struct {
	Version     int              `json:"version"`
	Clock       time.Duration    `json:"clock"`
	Config      LineageConfig    `json:"config"`
	Roots       []DerivationNode `json:"roots"`
	Credentials []DerivationNode `json:"credentials"`
}

// ShareRevocationLineage owns one derivation lineage per share root.
type ShareRevocationLineage struct {
	mu              sync.RWMutex
	cfg             LineageConfig
	clock           time.Duration
	roots           map[string]DerivationNode
	credentials     map[string]DerivationNode
	credentialCount map[string]int
}

// NewShareRevocationLineage builds an empty lineage book with the given limits.
func NewShareRevocationLineage(cfg LineageConfig) *ShareRevocationLineage {
	return &ShareRevocationLineage{
		cfg:             normalizeLineageConfig(cfg),
		roots:           make(map[string]DerivationNode),
		credentials:     make(map[string]DerivationNode),
		credentialCount: make(map[string]int),
	}
}

func normalizeLineageConfig(cfg LineageConfig) LineageConfig {
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = defaultMaxDepth
	}
	if cfg.MaxCredentials <= 0 {
		cfg.MaxCredentials = defaultMaxCredentials
	}
	return cfg
}

// Config returns the limits the lineage book was built with.
func (l *ShareRevocationLineage) Config() LineageConfig {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.cfg
}

// Advance moves the lineage clock forward by the given elapsed time.
func (l *ShareRevocationLineage) Advance(elapsed time.Duration) error {
	if elapsed < 0 {
		return errors.New("advance elapsed time must not be negative")
	}
	l.mu.Lock()
	l.clock += elapsed
	l.mu.Unlock()
	return nil
}

// RegisterRoot records one share root.
func (l *ShareRevocationLineage) RegisterRoot(rootID string) (DerivationNode, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if isBlankIdentifier(rootID) {
		return DerivationNode{}, ErrInvalidRoot
	}
	if _, exists := l.roots[rootID]; exists {
		return DerivationNode{}, ErrRootExists
	}

	root := DerivationNode{
		CredentialID: rootID,
		RootID:       rootID,
		Depth:        0,
		State:        RootStateActive,
		CreatedAt:    l.clock,
	}
	l.roots[rootID] = root
	return root, nil
}

// Derive records one credential derived from a root or from another credential.
func (l *ShareRevocationLineage) Derive(rootID, parentID, credentialID, kind string, revocable bool, lifetime time.Duration) (DerivationNode, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	root, exists := l.roots[rootID]
	if !exists {
		return DerivationNode{}, ErrRootNotFound
	}
	if root.State != RootStateActive {
		return DerivationNode{}, ErrRootSealed
	}
	if isBlankIdentifier(credentialID) {
		return DerivationNode{}, ErrInvalidCredential
	}
	if !isSupportedKind(kind) {
		return DerivationNode{}, ErrInvalidKind
	}
	if _, exists := l.credentials[credentialID]; exists {
		return DerivationNode{}, ErrCredentialExists
	}
	if _, exists := l.roots[credentialID]; exists {
		return DerivationNode{}, ErrCredentialExists
	}

	parent, exists := l.parentNodeLocked(rootID, parentID)
	if !exists || parent.RootID != rootID {
		return DerivationNode{}, ErrParentNotFound
	}

	depth := parent.Depth + 1
	if depth > l.cfg.MaxDepth {
		return DerivationNode{}, ErrDepthLimit
	}
	if l.credentialCount[rootID] >= l.cfg.MaxCredentials {
		return DerivationNode{}, ErrCredentialLimit
	}

	if kind == KindToken {
		if lifetime <= 0 {
			return DerivationNode{}, ErrInvalidLifetime
		}
		revocable = false
	}

	node := DerivationNode{
		CredentialID: credentialID,
		ParentID:     parentID,
		RootID:       rootID,
		Kind:         kind,
		Depth:        depth,
		Revocable:    revocable,
		State:        CredentialStateAvailable,
		CreatedAt:    l.clock,
		ConvergeAt:   l.clock + lifetime,
	}
	l.credentials[credentialID] = node
	l.credentialCount[rootID]++
	return node, nil
}

// Lineage returns every node of one root ordered by depth and credential identifier.
func (l *ShareRevocationLineage) Lineage(rootID string) []DerivationNode {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if _, exists := l.roots[rootID]; !exists {
		return nil
	}
	nodes := make([]DerivationNode, 0, len(l.credentials)+1)
	nodes = append(nodes, l.roots[rootID])
	for _, node := range l.credentials {
		if node.RootID == rootID {
			nodes = append(nodes, node)
		}
	}
	sortLineageNodes(nodes)
	return nodes
}

// LineageState reports the closure state of one root.
func (l *ShareRevocationLineage) LineageState(rootID string) (LineageReport, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.reportLocked(rootID)
}

// Credential returns one credential node.
func (l *ShareRevocationLineage) Credential(credentialID string) (DerivationNode, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	node, exists := l.credentials[credentialID]
	return node, exists
}

// SealRoot closes one root share against new derivations.
func (l *ShareRevocationLineage) SealRoot(rootID string) (DerivationNode, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sealRootLocked(rootID)
}

func (l *ShareRevocationLineage) sealRootLocked(rootID string) (DerivationNode, error) {
	root, exists := l.roots[rootID]
	if !exists {
		return DerivationNode{}, ErrRootNotFound
	}

	switch root.State {
	case RootStateActive:
		root.State = RootStateSealed
		l.roots[rootID] = root
		return root, nil
	case RootStateSealed, RootStateRevoked:
		return root, ErrStateConflict
	default:
		return root, ErrStateConflict
	}
}

// RevokeLayer revokes the nearest outstanding derivation layer of one root.
func (l *ShareRevocationLineage) RevokeLayer(rootID string) (LayerRevocation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revokeLayerLocked(rootID)
}

func (l *ShareRevocationLineage) revokeLayerLocked(rootID string) (LayerRevocation, error) {
	root, exists := l.roots[rootID]
	if !exists {
		return LayerRevocation{}, ErrRootNotFound
	}
	if root.State != RootStateSealed {
		return LayerRevocation{}, ErrLayerNotReady
	}

	nextDepth := -1
	for _, node := range l.credentials {
		if node.RootID != rootID || node.State != CredentialStateAvailable {
			continue
		}
		if nextDepth == -1 || node.Depth < nextDepth {
			nextDepth = node.Depth
		}
	}
	if nextDepth == -1 {
		return LayerRevocation{}, ErrLayerNotReady
	}

	batch := make([]DerivationNode, 0)
	for _, node := range l.credentials {
		if node.RootID == rootID && node.Depth == nextDepth && node.State == CredentialStateAvailable {
			batch = append(batch, node)
		}
	}
	sort.Slice(batch, func(i, j int) bool {
		return batch[i].CredentialID < batch[j].CredentialID
	})

	layer := LayerRevocation{
		RootID:  rootID,
		Depth:   nextDepth,
		Revoked: make([]string, 0, len(batch)),
		Pending: make([]string, 0),
	}
	for _, node := range batch {
		if node.Revocable {
			node.State = CredentialStateRevoked
			layer.Revoked = append(layer.Revoked, node.CredentialID)
		} else {
			node.State = CredentialStatePending
			layer.Pending = append(layer.Pending, node.CredentialID)
		}
		l.credentials[node.CredentialID] = node
	}
	sort.Strings(layer.Revoked)
	sort.Strings(layer.Pending)
	return layer, nil
}

// Revoke seals one root, revokes every layer and finalises the root when the lineage is closed.
func (l *ShareRevocationLineage) Revoke(rootID string) (LineageReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	root, exists := l.roots[rootID]
	if !exists {
		return LineageReport{}, ErrRootNotFound
	}

	switch root.State {
	case RootStateActive:
		if _, err := l.sealRootLocked(rootID); err != nil {
			return LineageReport{}, err
		}
	case RootStateRevoked:
		report, _ := l.reportLocked(rootID)
		return report, nil
	case RootStateSealed:
	default:
		return LineageReport{}, ErrStateConflict
	}

	for {
		_, err := l.revokeLayerLocked(rootID)
		if err == nil {
			continue
		}
		if errors.Is(err, ErrLayerNotReady) {
			break
		}
		return LineageReport{}, err
	}

	return l.checkConvergenceLocked(rootID)
}

// CheckConvergence converges tokens whose absolute deadline has passed and finalises a closed root.
func (l *ShareRevocationLineage) CheckConvergence(rootID string) (LineageReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.checkConvergenceLocked(rootID)
}

func (l *ShareRevocationLineage) checkConvergenceLocked(rootID string) (LineageReport, error) {
	if _, exists := l.roots[rootID]; !exists {
		return LineageReport{}, ErrRootNotFound
	}

	for credentialID, node := range l.credentials {
		if node.RootID != rootID || node.State != CredentialStatePending {
			continue
		}
		if node.ConvergeAt <= l.clock {
			node.State = CredentialStateConverged
			l.credentials[credentialID] = node
		}
	}

	l.finalizeClosedRootLocked(rootID)
	report, _ := l.reportLocked(rootID)
	return report, nil
}

// Unclosed returns every non-terminal credential node of one root ordered by depth and identifier.
func (l *ShareRevocationLineage) Unclosed(rootID string) []DerivationNode {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if _, exists := l.roots[rootID]; !exists {
		return nil
	}

	nodes := make([]DerivationNode, 0)
	for _, node := range l.credentials {
		if node.RootID != rootID {
			continue
		}
		if node.State == CredentialStateAvailable || node.State == CredentialStatePending {
			nodes = append(nodes, node)
		}
	}
	sortLineageNodes(nodes)
	return nodes
}

// DeleteCredential marks a manually deleted credential as revoked.
func (l *ShareRevocationLineage) DeleteCredential(credentialID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	node, exists := l.credentials[credentialID]
	if !exists {
		return ErrCredentialNotFound
	}

	node.State = CredentialStateRevoked
	l.credentials[credentialID] = node
	return nil
}

// Snapshot serialises roots, credentials and convergence deadlines for recovery.
func (l *ShareRevocationLineage) Snapshot() ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	payload := snapshotData{
		Version:     snapshotFormatVersion,
		Clock:       l.clock,
		Config:      l.cfg,
		Roots:       make([]DerivationNode, 0, len(l.roots)),
		Credentials: make([]DerivationNode, 0, len(l.credentials)),
	}
	for _, root := range l.roots {
		payload.Roots = append(payload.Roots, root)
	}
	for _, node := range l.credentials {
		payload.Credentials = append(payload.Credentials, node)
	}
	sort.Slice(payload.Roots, func(i, j int) bool {
		return payload.Roots[i].RootID < payload.Roots[j].RootID
	})
	sort.Slice(payload.Credentials, func(i, j int) bool {
		left := payload.Credentials[i]
		right := payload.Credentials[j]
		if left.RootID != right.RootID {
			return left.RootID < right.RootID
		}
		if left.Depth != right.Depth {
			return left.Depth < right.Depth
		}
		return left.CredentialID < right.CredentialID
	})

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal lineage snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the lineage book with a snapshot payload.
func (l *ShareRevocationLineage) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var payload snapshotData
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(payload, l.cfg); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	roots := make(map[string]DerivationNode, len(payload.Roots))
	for _, root := range payload.Roots {
		roots[root.RootID] = root
	}

	credentials := make(map[string]DerivationNode, len(payload.Credentials))
	counts := make(map[string]int, len(payload.Roots))
	for _, node := range payload.Credentials {
		credentials[node.CredentialID] = node
		counts[node.RootID]++
	}

	l.roots = roots
	l.credentials = credentials
	l.credentialCount = counts
	l.clock = payload.Clock
	return nil
}

func (l *ShareRevocationLineage) parentNodeLocked(rootID, parentID string) (DerivationNode, bool) {
	if parentID == rootID {
		root, exists := l.roots[rootID]
		return root, exists
	}
	parent, exists := l.credentials[parentID]
	return parent, exists
}

func (l *ShareRevocationLineage) reportLocked(rootID string) (LineageReport, bool) {
	root, exists := l.roots[rootID]
	if !exists {
		return LineageReport{}, false
	}

	report := LineageReport{
		RootID:    rootID,
		RootState: root.State,
		Revoked:   make([]string, 0),
		Pending:   make([]string, 0),
	}
	for _, node := range l.credentials {
		if node.RootID != rootID {
			continue
		}
		switch node.State {
		case CredentialStateRevoked:
			report.Revoked = append(report.Revoked, node.CredentialID)
		case CredentialStatePending:
			report.Pending = append(report.Pending, node.CredentialID)
		}
	}
	sort.Strings(report.Revoked)
	sort.Strings(report.Pending)
	report.Closed = root.State == RootStateRevoked
	return report, true
}

func (l *ShareRevocationLineage) lineageClosedLocked(rootID string) bool {
	for _, node := range l.credentials {
		if node.RootID != rootID {
			continue
		}
		if node.State != CredentialStateRevoked && node.State != CredentialStateConverged {
			return false
		}
	}
	return true
}

func (l *ShareRevocationLineage) finalizeClosedRootLocked(rootID string) {
	root, exists := l.roots[rootID]
	if !exists || root.State != RootStateSealed {
		return
	}
	if l.lineageClosedLocked(rootID) {
		root.State = RootStateRevoked
		l.roots[rootID] = root
	}
}

func sortLineageNodes(nodes []DerivationNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Depth != nodes[j].Depth {
			return nodes[i].Depth < nodes[j].Depth
		}
		return nodes[i].CredentialID < nodes[j].CredentialID
	})
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func isSupportedKind(kind string) bool {
	switch kind {
	case KindDownload, KindPreview, KindSubShare, KindToken:
		return true
	default:
		return false
	}
}

func validateSnapshot(payload snapshotData, cfg LineageConfig) error {
	if payload.Version != snapshotFormatVersion {
		return errors.New("unsupported snapshot version")
	}
	if payload.Clock < 0 {
		return errors.New("snapshot clock is negative")
	}

	rootByID := make(map[string]DerivationNode, len(payload.Roots))
	for _, root := range payload.Roots {
		if isBlankIdentifier(root.RootID) || root.RootID != root.CredentialID {
			return errors.New("invalid root identifier")
		}
		if root.Depth != 0 || root.ParentID != "" || root.Kind != "" {
			return errors.New("invalid root node")
		}
		if root.State != RootStateActive && root.State != RootStateSealed && root.State != RootStateRevoked {
			return errors.New("invalid root state")
		}
		if _, duplicate := rootByID[root.RootID]; duplicate {
			return errors.New("duplicate root")
		}
		rootByID[root.RootID] = root
	}

	credentialByID := make(map[string]DerivationNode, len(payload.Credentials))
	credentialCount := make(map[string]int, len(rootByID))
	for _, node := range payload.Credentials {
		if isBlankIdentifier(node.CredentialID) {
			return errors.New("invalid credential identifier")
		}
		if _, duplicate := credentialByID[node.CredentialID]; duplicate {
			return errors.New("duplicate credential")
		}
		if _, rootCollision := rootByID[node.CredentialID]; rootCollision {
			return errors.New("credential identifier collides with root")
		}
		if _, exists := rootByID[node.RootID]; !exists {
			return errors.New("credential belongs to missing root")
		}
		if !isSupportedKind(node.Kind) {
			return errors.New("invalid credential kind")
		}
		if node.Depth < 1 || node.Depth > cfg.MaxDepth {
			return errors.New("credential depth outside configured limit")
		}
		if node.State != CredentialStateAvailable &&
			node.State != CredentialStatePending &&
			node.State != CredentialStateRevoked &&
			node.State != CredentialStateConverged {
			return errors.New("invalid credential state")
		}
		if node.CreatedAt < 0 || node.ConvergeAt < 0 {
			return errors.New("credential clock value is negative")
		}
		if node.Kind == KindToken && node.Revocable {
			return errors.New("token cannot be revocable")
		}

		credentialByID[node.CredentialID] = node
		credentialCount[node.RootID]++
	}

	for _, count := range credentialCount {
		if count > cfg.MaxCredentials {
			return errors.New("credential count exceeds configured limit")
		}
	}

	for _, node := range payload.Credentials {
		var parentDepth int
		if node.ParentID == node.RootID {
			parentDepth = 0
		} else {
			parent, exists := credentialByID[node.ParentID]
			if !exists || parent.RootID != node.RootID {
				return errors.New("credential parent is missing or foreign")
			}
			parentDepth = parent.Depth
		}
		if node.Depth != parentDepth+1 {
			return errors.New("credential depth does not follow parent")
		}
	}

	for _, root := range payload.Roots {
		if root.State == RootStateRevoked {
			for _, node := range payload.Credentials {
				if node.RootID != root.RootID {
					continue
				}
				if node.State != CredentialStateRevoked && node.State != CredentialStateConverged {
					return errors.New("revoked root has an open credential")
				}
			}
		}
	}

	return nil
}
