package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// ShareRevocationLineage owns one derivation lineage per share root.
type ShareRevocationLineage struct {
	cfg LineageConfig
}

// NewShareRevocationLineage builds an empty lineage book with the given limits.
func NewShareRevocationLineage(cfg LineageConfig) *ShareRevocationLineage {
	return &ShareRevocationLineage{cfg: cfg}
}

// Config returns the limits the lineage book was built with.
func (l *ShareRevocationLineage) Config() LineageConfig {
	return l.cfg
}

// Advance moves the lineage clock forward by the given elapsed time.
func (l *ShareRevocationLineage) Advance(elapsed time.Duration) error {
	return errNotImplemented
}

// RegisterRoot records one share root.
func (l *ShareRevocationLineage) RegisterRoot(rootID string) (DerivationNode, error) {
	return DerivationNode{}, errNotImplemented
}

// Derive records one credential derived from a root or from another credential.
func (l *ShareRevocationLineage) Derive(rootID, parentID, credentialID, kind string, revocable bool, lifetime time.Duration) (DerivationNode, error) {
	return DerivationNode{}, errNotImplemented
}

// Lineage returns every node of one root ordered by depth and credential identifier.
func (l *ShareRevocationLineage) Lineage(rootID string) []DerivationNode {
	return nil
}

// LineageState reports the closure state of one root.
func (l *ShareRevocationLineage) LineageState(rootID string) (LineageReport, bool) {
	return LineageReport{}, false
}

// Credential returns one credential node.
func (l *ShareRevocationLineage) Credential(credentialID string) (DerivationNode, bool) {
	return DerivationNode{}, false
}

// SealRoot closes one root share against new derivations.
func (l *ShareRevocationLineage) SealRoot(rootID string) (DerivationNode, error) {
	return DerivationNode{}, errNotImplemented
}

// RevokeLayer revokes the nearest outstanding derivation layer of one root.
func (l *ShareRevocationLineage) RevokeLayer(rootID string) (LayerRevocation, error) {
	return LayerRevocation{}, errNotImplemented
}

// Revoke seals one root, revokes every layer and finalises the root when the lineage is closed.
func (l *ShareRevocationLineage) Revoke(rootID string) (LineageReport, error) {
	return LineageReport{}, errNotImplemented
}

// CheckConvergence converges tokens whose absolute deadline has passed and finalises a closed root.
func (l *ShareRevocationLineage) CheckConvergence(rootID string) (LineageReport, error) {
	return LineageReport{}, errNotImplemented
}

// Unclosed returns every non-terminal node of one root ordered by depth and identifier.
func (l *ShareRevocationLineage) Unclosed(rootID string) []DerivationNode {
	return nil
}

// DeleteCredential marks a manually deleted credential as revoked.
func (l *ShareRevocationLineage) DeleteCredential(credentialID string) error {
	return errNotImplemented
}

// Snapshot serialises roots, credentials and convergence deadlines for recovery.
func (l *ShareRevocationLineage) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the lineage book with a snapshot payload.
func (l *ShareRevocationLineage) Restore(data []byte) error {
	return errNotImplemented
}
