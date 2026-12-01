package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidFacet    = errors.New("invalid facet")
	ErrFacetExists     = errors.New("facet already registered")
	ErrFacetNotFound   = errors.New("facet not found")
	ErrFacetLimit      = errors.New("facet limit reached")
	ErrFacetRetired    = errors.New("facet is retired")
	ErrDuplicateValue  = errors.New("duplicate facet value")
	ErrValueLimit      = errors.New("facet value limit reached")
	ErrUnknownValue    = errors.New("unknown facet value")
	ErrVersionConflict = errors.New("filter version conflict")
	ErrBadSnapshot     = errors.New("malformed facet snapshot")
)

// FacetConfig carries the hard limits of the planner.
type FacetConfig struct {
	MaxFacets         int
	MaxValuesPerFacet int
	RetainedVersions  int
}

// FacetValue binds one facet value to the items that carry it.
type FacetValue struct {
	Value   string
	ItemIDs []string
}

// FacetSpec is the registration payload of one facet.
type FacetSpec struct {
	Name   string
	Values []FacetValue
}

// FacetInfo is the readable state of one facet.
type FacetInfo struct {
	Name     string
	Values   []string
	Retired  bool
	ValueIDs map[string][]string
}

// SelectionState is the selection of one facet at one filter version.
type SelectionState struct {
	Facet   string
	Values  []string
	Version int
}

// FacetCount is the count of one value under the current filter scope.
type FacetCount struct {
	Facet string
	Value string
	Count int
}

// FacetCounts is one immutable counts snapshot.
type FacetCounts struct {
	Version int
	Entries []FacetCount
}

// SearchResult is the result set at one filter version.
type SearchResult struct {
	Version int
	ItemIDs []string
	Total   int
}

// SearchView pairs a result set with counts of the same version.
type SearchView struct {
	Version int
	Result  SearchResult
	Counts  FacetCounts
}

// FacetExplanation explains how one facet count was scoped.
type FacetExplanation struct {
	Facet    string
	Version  int
	Excluded string
	Kept     []string
	Steps    []string
}

// SearchFacetPlanner owns facets, selections, counts and filter versions.
type SearchFacetPlanner struct {
	cfg FacetConfig
}

// NewSearchFacetPlanner builds an empty planner with the given limits.
func NewSearchFacetPlanner(cfg FacetConfig) *SearchFacetPlanner {
	return &SearchFacetPlanner{cfg: cfg}
}

// Config returns the limits the planner was built with.
func (p *SearchFacetPlanner) Config() FacetConfig {
	return p.cfg
}

// RegisterFacet adds one facet with its values and item membership.
func (p *SearchFacetPlanner) RegisterFacet(spec FacetSpec) (FacetInfo, error) {
	return FacetInfo{}, errNotImplemented
}

// RetireFacet takes a facet out of results and counts.
func (p *SearchFacetPlanner) RetireFacet(name string) error {
	return errNotImplemented
}

// Facets returns every registered facet in registration order.
func (p *SearchFacetPlanner) Facets() []FacetInfo {
	return nil
}

// Select replaces the selection of one facet.
func (p *SearchFacetPlanner) Select(facet string, values []string) (SelectionState, error) {
	return SelectionState{}, errNotImplemented
}

// ClearFacet removes the selection of one facet.
func (p *SearchFacetPlanner) ClearFacet(facet string) error {
	return errNotImplemented
}

// ClearAll removes every selection in one version step.
func (p *SearchFacetPlanner) ClearAll() error {
	return errNotImplemented
}

// SelectionVersion returns the current filter version.
func (p *SearchFacetPlanner) SelectionVersion() int {
	return 0
}

// Selections returns the active selections in facet registration order.
func (p *SearchFacetPlanner) Selections() []SelectionState {
	return nil
}

// ComputeCounts computes and retains the counts of the current version.
func (p *SearchFacetPlanner) ComputeCounts() (FacetCounts, error) {
	return FacetCounts{}, errNotImplemented
}

// Query returns the result set of the current version.
func (p *SearchFacetPlanner) Query() (SearchResult, error) {
	return SearchResult{}, errNotImplemented
}

// QueryWithCounts returns the result set and all facet counts at one version.
func (p *SearchFacetPlanner) QueryWithCounts() (SearchView, error) {
	return SearchView{}, errNotImplemented
}

// Join pairs a result set with counts only when their versions agree.
func (p *SearchFacetPlanner) Join(result SearchResult, counts FacetCounts) (SearchView, error) {
	return SearchView{}, errNotImplemented
}

// ExplainCounts explains the scope of one facet count.
func (p *SearchFacetPlanner) ExplainCounts(facet string) (FacetExplanation, error) {
	return FacetExplanation{}, errNotImplemented
}

// CountVersions returns the retained count versions, newest first.
func (p *SearchFacetPlanner) CountVersions() []int {
	return nil
}

// CountsAt returns one retained counts snapshot.
func (p *SearchFacetPlanner) CountsAt(version int) (FacetCounts, bool) {
	return FacetCounts{}, false
}

// Snapshot serialises facets, selections, versions and retained counts.
func (p *SearchFacetPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner content with a snapshot payload.
func (p *SearchFacetPlanner) Restore(data []byte) error {
	return errNotImplemented
}
