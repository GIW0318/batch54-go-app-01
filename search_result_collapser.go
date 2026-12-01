package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidDocument = errors.New("invalid search document")
	ErrDuplicateResult = errors.New("duplicate search result")
	ErrResultNotFound  = errors.New("search result not found")
	ErrInvalidGroupKey = errors.New("invalid group key")
	ErrGroupNotFound   = errors.New("result group not found")
	ErrGroupLimit      = errors.New("result group limit reached")
	ErrGroupFull       = errors.New("result group is full")
	ErrReselectLimit   = errors.New("representative reselect limit reached")
	ErrBadSnapshot     = errors.New("malformed collapser snapshot")
)

// CollapseConfig carries the grouping and reselect ceilings.
type CollapseConfig struct {
	MaxGroups            int
	MaxResultsPerGroup   int
	MaxReselectsPerGroup int
}

// SearchDocument is one ranked result that may be folded into a group.
type SearchDocument struct {
	Key      string
	GroupKey string
	Score    float64
	Title    string
}

// CollapsedGroup is the folded view of one result group.
type CollapsedGroup struct {
	GroupKey       string
	Count          int
	Collapsed      bool
	Representative string
}

// CollapseExplanation describes why a group currently looks the way it does.
type CollapseExplanation struct {
	GroupKey       string
	Count          int
	Representative string
	Collapsed      bool
	Reason         string
	ComparedAt     time.Time
}

// SearchResultCollapser folds ranked results into groups with one representative.
type SearchResultCollapser struct {
	cfg CollapseConfig
	now time.Time
}

// NewSearchResultCollapser builds an empty collapser with the given ceilings.
func NewSearchResultCollapser(cfg CollapseConfig) *SearchResultCollapser {
	return &SearchResultCollapser{cfg: cfg}
}

// Config returns the ceilings the collapser was built with.
func (c *SearchResultCollapser) Config() CollapseConfig {
	return c.cfg
}

// SetNow moves the collapser clock used by explanations.
func (c *SearchResultCollapser) SetNow(now time.Time) {
}

// SubmitResult adds one ranked result to the pre-collapse set.
func (c *SearchResultCollapser) SubmitResult(doc SearchDocument) error {
	return errNotImplemented
}

// SetGroupKey moves one result to another group.
func (c *SearchResultCollapser) SetGroupKey(docKey, groupKey string) error {
	return errNotImplemented
}

// UpdateScore changes the ranking score of one result.
func (c *SearchResultCollapser) UpdateScore(docKey string, score float64) error {
	return errNotImplemented
}

// Collapse folds one group to its representative without changing the count.
func (c *SearchResultCollapser) Collapse(groupKey string) (CollapsedGroup, error) {
	return CollapsedGroup{}, errNotImplemented
}

// CollapseAll folds every group.
func (c *SearchResultCollapser) CollapseAll() ([]CollapsedGroup, error) {
	return nil, errNotImplemented
}

// GroupCount returns the pre-collapse result count of one group.
func (c *SearchResultCollapser) GroupCount(groupKey string) (int, error) {
	return 0, errNotImplemented
}

// Representative returns the current representative of one group.
func (c *SearchResultCollapser) Representative(groupKey string) (SearchDocument, error) {
	return SearchDocument{}, errNotImplemented
}

// Reselect recomputes the representative of one group.
func (c *SearchResultCollapser) Reselect(groupKey string) (CollapsedGroup, error) {
	return CollapsedGroup{}, errNotImplemented
}

// Expand returns every result of one group in ranked order.
func (c *SearchResultCollapser) Expand(groupKey string) ([]SearchDocument, error) {
	return nil, errNotImplemented
}

// Explain reports the count, representative and reason of one group.
func (c *SearchResultCollapser) Explain(groupKey string) (CollapseExplanation, error) {
	return CollapseExplanation{}, errNotImplemented
}

// DeleteResult removes one result from the pre-collapse set.
func (c *SearchResultCollapser) DeleteResult(docKey string) error {
	return errNotImplemented
}

// Groups returns every group in group key order.
func (c *SearchResultCollapser) Groups() []CollapsedGroup {
	return nil
}

// Results returns the pre-collapse results of one group in ranked order.
func (c *SearchResultCollapser) Results(groupKey string) []SearchDocument {
	return nil
}

// Snapshot serialises groups, result membership and reselect counters.
func (c *SearchResultCollapser) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the collapser content with a snapshot payload.
func (c *SearchResultCollapser) Restore(data []byte) error {
	return errNotImplemented
}
