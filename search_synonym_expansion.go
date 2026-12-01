package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidWord      = errors.New("invalid word")
	ErrRelationExists   = errors.New("synonym relation already exists")
	ErrRelationNotFound = errors.New("synonym relation not found")
	ErrRelationLimit    = errors.New("synonym relation limit reached")
	ErrNoExpansion      = errors.New("no expansion recorded for word")
	ErrBadSnapshot      = errors.New("malformed synonym snapshot")
)

// Reasons reported when an expansion stops early.
const (
	ExpansionReasonNone   = ""
	ExpansionReasonCycle  = "cycle"
	ExpansionReasonDepth  = "depth"
	ExpansionReasonBudget = "budget"
)

// ExpansionConfig carries the depth, result and relation budgets.
type ExpansionConfig struct {
	MaxDepth     int
	MaxResults   int
	MaxRelations int
}

// SynonymEdge is one directed synonym relation between two words.
type SynonymEdge struct {
	From string
	To   string
}

// ExpansionNode is one word reached during an expansion.
type ExpansionNode struct {
	Word  string
	Depth int
	Via   string
}

// ExpansionResult is the ordered outcome of one expansion query.
type ExpansionResult struct {
	Word        string
	Nodes       []ExpansionNode
	Visited     []string
	CycleWords  []string
	Reason      string
	TruncatedAt int
	ExpandedAt  time.Time
}

// SearchSynonymExpansion owns the directed synonym relations and expansions.
type SearchSynonymExpansion struct {
	cfg ExpansionConfig
}

// NewSearchSynonymExpansion builds an empty relation set with the given budgets.
func NewSearchSynonymExpansion(cfg ExpansionConfig) *SearchSynonymExpansion {
	return &SearchSynonymExpansion{cfg: cfg}
}

// Config returns the budgets the expansion set was built with.
func (s *SearchSynonymExpansion) Config() ExpansionConfig {
	return s.cfg
}

// SetNow moves the clock recorded on expansions.
func (s *SearchSynonymExpansion) SetNow(now time.Time) {
}

// AddRelation records one directed synonym relation.
func (s *SearchSynonymExpansion) AddRelation(from, to string) error {
	return errNotImplemented
}

// RemoveRelation drops one directed synonym relation.
func (s *SearchSynonymExpansion) RemoveRelation(from, to string) error {
	return errNotImplemented
}

// RelationExists reports whether a directed relation is present.
func (s *SearchSynonymExpansion) RelationExists(from, to string) (bool, error) {
	return false, errNotImplemented
}

// Outgoing lists the direct neighbors of a word in dictionary order.
func (s *SearchSynonymExpansion) Outgoing(word string) ([]string, error) {
	return nil, errNotImplemented
}

// Expand propagates from one word layer by layer under the configured budgets.
func (s *SearchSynonymExpansion) Expand(word string) (ExpansionResult, error) {
	return ExpansionResult{}, errNotImplemented
}

// TruncationReason reports why the last expansion of a word stopped early.
func (s *SearchSynonymExpansion) TruncationReason(word string) (string, error) {
	return "", errNotImplemented
}

// LastExpansion returns the last recorded expansion of a word.
func (s *SearchSynonymExpansion) LastExpansion(word string) (ExpansionResult, bool) {
	return ExpansionResult{}, false
}

// RelationCount counts the directed relations currently stored.
func (s *SearchSynonymExpansion) RelationCount() int {
	return 0
}

// WordCount counts the distinct words currently stored.
func (s *SearchSynonymExpansion) WordCount() int {
	return 0
}

// Snapshot serialises the relation set for recovery.
func (s *SearchSynonymExpansion) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the relation set with a snapshot payload.
func (s *SearchSynonymExpansion) Restore(data []byte) error {
	return errNotImplemented
}
