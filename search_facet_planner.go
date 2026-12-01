package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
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

const (
	defaultMaxFacets         = 32
	defaultMaxValuesPerFacet = 500
	defaultRetainedVersions  = 5
	snapshotFormatVersion    = 1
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

type facetState struct {
	name    string
	values  []string
	items   map[string][]string
	members map[string]map[string]struct{}
	retired bool
}

type snapshotFile struct {
	Format     int                 `json:"format"`
	Version    int                 `json:"version"`
	Facets     []snapshotFacet     `json:"facets"`
	Selections []snapshotSelection `json:"selections"`
	Counts     []FacetCounts       `json:"counts"`
}

type snapshotFacet struct {
	Name    string       `json:"name"`
	Retired bool         `json:"retired"`
	Values  []FacetValue `json:"values"`
}

type snapshotSelection struct {
	Facet  string   `json:"facet"`
	Values []string `json:"values"`
}

// SearchFacetPlanner owns facets, selections, counts and filter versions.
//
// Every mutating operation updates the selection, the filter version and the
// retained count caliber inside one critical section, so readers always
// observe either the complete old state or the complete new state.
type SearchFacetPlanner struct {
	mu         sync.Mutex
	cfg        FacetConfig
	facets     []*facetState
	version    int
	selections map[string][]string
	counts     map[int]FacetCounts
}

// NewSearchFacetPlanner builds an empty planner with the given limits.
// Zero-valued limits fall back to the module hard limits (32 facets,
// 500 values per facet, 5 retained count versions).
func NewSearchFacetPlanner(cfg FacetConfig) *SearchFacetPlanner {
	if cfg.MaxFacets <= 0 {
		cfg.MaxFacets = defaultMaxFacets
	}
	if cfg.MaxValuesPerFacet <= 0 {
		cfg.MaxValuesPerFacet = defaultMaxValuesPerFacet
	}
	if cfg.RetainedVersions <= 0 {
		cfg.RetainedVersions = defaultRetainedVersions
	}
	return &SearchFacetPlanner{
		cfg:        cfg,
		selections: make(map[string][]string),
		counts:     make(map[int]FacetCounts),
	}
}

// Config returns the limits the planner was built with.
func (p *SearchFacetPlanner) Config() FacetConfig {
	return p.cfg
}

// RegisterFacet adds one facet with its values and item membership.
func (p *SearchFacetPlanner) RegisterFacet(spec FacetSpec) (FacetInfo, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return FacetInfo{}, ErrInvalidFacet
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.findFacetLocked(name) != nil {
		return FacetInfo{}, ErrFacetExists
	}
	if len(p.facets) >= p.cfg.MaxFacets {
		return FacetInfo{}, ErrFacetLimit
	}
	if len(spec.Values) > p.cfg.MaxValuesPerFacet {
		return FacetInfo{}, ErrValueLimit
	}

	valueNames := make(map[string]struct{}, len(spec.Values))
	for _, value := range spec.Values {
		if _, duplicate := valueNames[value.Value]; duplicate {
			return FacetInfo{}, ErrDuplicateValue
		}
		valueNames[value.Value] = struct{}{}
	}

	facet := &facetState{
		name:    name,
		values:  make([]string, 0, len(spec.Values)),
		items:   make(map[string][]string, len(spec.Values)),
		members: make(map[string]map[string]struct{}, len(spec.Values)),
	}
	for _, value := range spec.Values {
		facet.values = append(facet.values, value.Value)
		ids := cloneStrings(value.ItemIDs)
		facet.items[value.Value] = ids
		memberSet := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			memberSet[id] = struct{}{}
		}
		facet.members[value.Value] = memberSet
	}

	p.facets = append(p.facets, facet)
	// The catalog changed at the current filter version; a cached caliber from
	// before the registration must not be served again.
	delete(p.counts, p.version)

	return facetInfoLocked(facet), nil
}

// RetireFacet takes a facet out of results and counts. Retiring a facet that
// currently has a selection removes that selection and advances the filter
// version exactly once.
func (p *SearchFacetPlanner) RetireFacet(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	facet := p.findFacetLocked(name)
	if facet == nil {
		return ErrFacetNotFound
	}
	if facet.retired {
		return nil
	}

	facet.retired = true
	if len(p.selections[name]) > 0 {
		delete(p.selections, name)
		p.version++
	}
	// Drop any cached counts of the current version so the retired facet can
	// never reappear in a recomputed caliber. Historical snapshots retained
	// under older versions stay untouched.
	delete(p.counts, p.version)
	return nil
}

// Facets returns every registered facet in registration order, including
// retired ones flagged with Retired.
func (p *SearchFacetPlanner) Facets() []FacetInfo {
	p.mu.Lock()
	defer p.mu.Unlock()

	infos := make([]FacetInfo, 0, len(p.facets))
	for _, facet := range p.facets {
		infos = append(infos, facetInfoLocked(facet))
	}
	return infos
}

// Select replaces the selection of one facet. A repeated equivalent selection
// does not advance the filter version; only a real change does.
func (p *SearchFacetPlanner) Select(facet string, values []string) (SelectionState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	target := p.findFacetLocked(facet)
	if target == nil {
		return SelectionState{}, ErrFacetNotFound
	}
	if target.retired {
		return SelectionState{}, ErrFacetRetired
	}

	canonical := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, known := target.members[value]; !known {
			return SelectionState{}, ErrUnknownValue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		canonical = append(canonical, value)
	}

	current := p.selections[facet]
	if sameStringSet(current, canonical) {
		return SelectionState{
			Facet:   facet,
			Values:  cloneStrings(current),
			Version: p.version,
		}, nil
	}

	if len(canonical) == 0 {
		delete(p.selections, facet)
	} else {
		p.selections[facet] = canonical
	}
	p.version++

	return SelectionState{
		Facet:   facet,
		Values:  cloneStrings(canonical),
		Version: p.version,
	}, nil
}

// ClearFacet removes the selection of one facet. Clearing a facet without a
// selection is a no-op and does not advance the version.
func (p *SearchFacetPlanner) ClearFacet(facet string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	target := p.findFacetLocked(facet)
	if target == nil {
		return ErrFacetNotFound
	}
	if target.retired {
		// Retirement already removed the selection; the operation is idempotent.
		return nil
	}

	current := p.selections[facet]
	if len(current) == 0 {
		return nil
	}
	delete(p.selections, facet)
	p.version++
	return nil
}

// ClearAll removes every selection in a single version step.
func (p *SearchFacetPlanner) ClearAll() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.selections) == 0 {
		return nil
	}
	p.selections = make(map[string][]string)
	p.version++
	return nil
}

// SelectionVersion returns the current filter version.
func (p *SearchFacetPlanner) SelectionVersion() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.version
}

// Selections returns the active selections in facet registration order.
func (p *SearchFacetPlanner) Selections() []SelectionState {
	p.mu.Lock()
	defer p.mu.Unlock()

	states := make([]SelectionState, 0, len(p.facets))
	for _, facet := range p.facets {
		if facet.retired {
			continue
		}
		values := p.selections[facet.name]
		if len(values) == 0 {
			continue
		}
		states = append(states, SelectionState{
			Facet:   facet.name,
			Values:  cloneStrings(values),
			Version: p.version,
		})
	}
	return states
}

// ComputeCounts computes the counts of the current version and retains the
// snapshot. Repeating the call at the same version returns the retained
// snapshot; retention evicts the oldest versions first.
func (p *SearchFacetPlanner) ComputeCounts() (FacetCounts, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.countsForCurrentLocked(), nil
}

// Query returns the result set of the current version.
func (p *SearchFacetPlanner) Query() (SearchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return cloneResult(p.buildResultLocked(p.version)), nil
}

// QueryWithCounts returns the result set and all facet counts at one shared
// filter version, computed under a single critical section.
func (p *SearchFacetPlanner) QueryWithCounts() (SearchView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	result := p.buildResultLocked(p.version)
	counts := p.countsForCurrentLocked()
	return SearchView{
		Version: p.version,
		Result:  cloneResult(result),
		Counts:  counts,
	}, nil
}

// Join pairs a result set with counts only when both carry the current filter
// version and agree with each other. Any mismatch returns ErrVersionConflict
// and no view.
func (p *SearchFacetPlanner) Join(result SearchResult, counts FacetCounts) (SearchView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if result.Version != p.version || counts.Version != p.version || result.Version != counts.Version {
		return SearchView{}, ErrVersionConflict
	}
	return SearchView{
		Version: p.version,
		Result:  cloneResult(result),
		Counts:  cloneCounts(counts),
	}, nil
}

// ExplainCounts explains the counting scope of one facet at the current
// version: the explained facet excludes its own selection while every other
// selected facet is kept as an intersection constraint.
func (p *SearchFacetPlanner) ExplainCounts(facet string) (FacetExplanation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	target := p.findFacetLocked(facet)
	if target == nil {
		return FacetExplanation{}, ErrFacetNotFound
	}
	if target.retired {
		return FacetExplanation{}, ErrFacetRetired
	}

	explanation := FacetExplanation{
		Facet:    facet,
		Version:  p.version,
		Excluded: facet,
		Kept:     make([]string, 0),
		Steps:    make([]string, 0),
	}
	explanation.Steps = append(explanation.Steps,
		fmt.Sprintf("当前过滤版本为 v%d；计数按分面逐个计算，结果集与全部分面计数共用该版本。", p.version))
	if own := p.selections[facet]; len(own) > 0 {
		explanation.Steps = append(explanation.Steps,
			fmt.Sprintf("分面 %q 的计数排除自身选择 %v：本面口径只受其他分面约束。", facet, cloneStrings(own)))
	} else {
		explanation.Steps = append(explanation.Steps,
			fmt.Sprintf("分面 %q 当前没有选择，本面计数不施加自身约束。", facet))
	}
	for _, other := range p.facets {
		if other.name == facet || other.retired {
			continue
		}
		values := p.selections[other.name]
		if len(values) == 0 {
			continue
		}
		explanation.Kept = append(explanation.Kept, other.name)
		explanation.Steps = append(explanation.Steps,
			fmt.Sprintf("保留其他分面 %q 的选择 %v，其取值并集与当前范围取交集。", other.name, cloneStrings(values)))
	}
	explanation.Steps = append(explanation.Steps,
		fmt.Sprintf("计数覆盖分面 %q 的全部 %d 个取值（包含计数为 0 的取值），按分面登记顺序与面内取值顺序输出。",
			facet, len(target.values)))
	return explanation, nil
}

// CountVersions returns the retained count versions, newest first.
func (p *SearchFacetPlanner) CountVersions() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.retainedVersionsLocked()
}

// CountsAt returns one retained counts snapshot.
func (p *SearchFacetPlanner) CountsAt(version int) (FacetCounts, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	counts, ok := p.counts[version]
	if !ok {
		return FacetCounts{}, false
	}
	return cloneCounts(counts), true
}

// Snapshot serialises facets, selections, the filter version and the retained
// count snapshots.
func (p *SearchFacetPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	payload := snapshotFile{
		Format:  snapshotFormatVersion,
		Version: p.version,
		Facets:  make([]snapshotFacet, 0, len(p.facets)),
		Counts:  make([]FacetCounts, 0, len(p.counts)),
	}
	for _, facet := range p.facets {
		entry := snapshotFacet{
			Name:    facet.name,
			Retired: facet.retired,
			Values:  make([]FacetValue, 0, len(facet.values)),
		}
		for _, value := range facet.values {
			entry.Values = append(entry.Values, FacetValue{
				Value:   value,
				ItemIDs: cloneStrings(facet.items[value]),
			})
		}
		payload.Facets = append(payload.Facets, entry)
	}
	for _, facet := range p.facets {
		if facet.retired {
			continue
		}
		values := p.selections[facet.name]
		if len(values) == 0 {
			continue
		}
		payload.Selections = append(payload.Selections, snapshotSelection{
			Facet:  facet.name,
			Values: cloneStrings(values),
		})
	}
	for _, version := range p.retainedVersionsLocked() {
		payload.Counts = append(payload.Counts, cloneCounts(p.counts[version]))
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the planner content with a snapshot payload. The payload
// is fully parsed and validated before any state is swapped, so a damaged
// payload leaves the planner untouched and reports ErrBadSnapshot.
func (p *SearchFacetPlanner) Restore(data []byte) error {
	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormatVersion || payload.Version < 0 {
		return ErrBadSnapshot
	}

	newFacets := make([]*facetState, 0, len(payload.Facets))
	facetIndex := make(map[string]*facetState, len(payload.Facets))
	for _, rawFacet := range payload.Facets {
		if rawFacet.Name == "" {
			return ErrBadSnapshot
		}
		if _, exists := facetIndex[rawFacet.Name]; exists {
			return ErrBadSnapshot
		}
		facet := &facetState{
			name:    rawFacet.Name,
			retired: rawFacet.Retired,
			values:  make([]string, 0, len(rawFacet.Values)),
			items:   make(map[string][]string, len(rawFacet.Values)),
			members: make(map[string]map[string]struct{}, len(rawFacet.Values)),
		}
		valueSeen := make(map[string]struct{}, len(rawFacet.Values))
		for _, rawValue := range rawFacet.Values {
			if _, duplicate := valueSeen[rawValue.Value]; duplicate {
				return ErrBadSnapshot
			}
			valueSeen[rawValue.Value] = struct{}{}
			facet.values = append(facet.values, rawValue.Value)
			ids := cloneStrings(rawValue.ItemIDs)
			facet.items[rawValue.Value] = ids
			memberSet := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				memberSet[id] = struct{}{}
			}
			facet.members[rawValue.Value] = memberSet
		}
		facetIndex[rawFacet.Name] = facet
		newFacets = append(newFacets, facet)
	}

	newSelections := make(map[string][]string)
	for _, rawSelection := range payload.Selections {
		facet := facetIndex[rawSelection.Facet]
		if facet == nil || facet.retired {
			return ErrBadSnapshot
		}
		values := make([]string, 0, len(rawSelection.Values))
		valueSeen := make(map[string]struct{}, len(rawSelection.Values))
		for _, value := range rawSelection.Values {
			if _, known := facet.members[value]; !known {
				return ErrBadSnapshot
			}
			if _, duplicate := valueSeen[value]; duplicate {
				continue
			}
			valueSeen[value] = struct{}{}
			values = append(values, value)
		}
		if len(values) > 0 {
			newSelections[rawSelection.Facet] = values
		}
	}

	newCounts := make(map[int]FacetCounts, len(payload.Counts))
	for _, rawCounts := range payload.Counts {
		if rawCounts.Version < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := newCounts[rawCounts.Version]; duplicate {
			return ErrBadSnapshot
		}
		for _, entry := range rawCounts.Entries {
			facet := facetIndex[entry.Facet]
			if facet == nil {
				return ErrBadSnapshot
			}
			if _, known := facet.members[entry.Value]; !known {
				return ErrBadSnapshot
			}
		}
		newCounts[rawCounts.Version] = cloneCounts(rawCounts)
	}

	p.mu.Lock()
	p.facets = newFacets
	p.selections = newSelections
	p.version = payload.Version
	p.counts = newCounts
	p.mu.Unlock()
	return nil
}

// findFacetLocked returns the registered facet with the given name, or nil.
// Callers must hold p.mu.
func (p *SearchFacetPlanner) findFacetLocked(name string) *facetState {
	for _, facet := range p.facets {
		if facet.name == name {
			return facet
		}
	}
	return nil
}

// activeFacetsLocked returns non-retired facets in registration order.
// Callers must hold p.mu.
func (p *SearchFacetPlanner) activeFacetsLocked() []*facetState {
	active := make([]*facetState, 0, len(p.facets))
	for _, facet := range p.facets {
		if !facet.retired {
			active = append(active, facet)
		}
	}
	return active
}

// universeLocked collects every item id carried by any active facet value.
// Callers must hold p.mu.
func (p *SearchFacetPlanner) universeLocked() map[string]struct{} {
	universe := make(map[string]struct{})
	for _, facet := range p.activeFacetsLocked() {
		for _, value := range facet.values {
			for id := range facet.members[value] {
				universe[id] = struct{}{}
			}
		}
	}
	return universe
}

// buildResultLocked computes the sorted, de-duplicated result set for the
// current version: selected values inside one facet union, facets intersect.
// Callers must hold p.mu.
func (p *SearchFacetPlanner) buildResultLocked(version int) SearchResult {
	scope := p.universeLocked()
	for _, facet := range p.activeFacetsLocked() {
		selected := p.selections[facet.name]
		if len(selected) == 0 {
			continue
		}
		scope = intersectSets(scope, selectedUnionLocked(facet, selected))
		if len(scope) == 0 {
			break
		}
	}

	itemIDs := make([]string, 0, len(scope))
	for id := range scope {
		itemIDs = append(itemIDs, id)
	}
	sort.Strings(itemIDs)
	return SearchResult{Version: version, ItemIDs: itemIDs, Total: len(itemIDs)}
}

// buildCountsLocked computes every active facet's counts under the caliber
// that excludes the facet's own selection and keeps all other selections.
// Entries follow facet registration order and in-facet value order, and zero
// counts are retained. Callers must hold p.mu.
func (p *SearchFacetPlanner) buildCountsLocked(version int) FacetCounts {
	active := p.activeFacetsLocked()
	entries := make([]FacetCount, 0)
	for _, target := range active {
		scope := p.universeLocked()
		for _, other := range active {
			if other.name == target.name {
				continue
			}
			selected := p.selections[other.name]
			if len(selected) == 0 {
				continue
			}
			scope = intersectSets(scope, selectedUnionLocked(other, selected))
			if len(scope) == 0 {
				break
			}
		}

		for _, value := range target.values {
			count := 0
			for id := range target.members[value] {
				if _, inScope := scope[id]; inScope {
					count++
				}
			}
			entries = append(entries, FacetCount{
				Facet: target.name,
				Value: value,
				Count: count,
			})
		}
	}
	return FacetCounts{Version: version, Entries: entries}
}

// countsForCurrentLocked returns the retained snapshot for the current
// version when present, otherwise computes, retains and returns it.
// Callers must hold p.mu.
func (p *SearchFacetPlanner) countsForCurrentLocked() FacetCounts {
	if cached, ok := p.counts[p.version]; ok {
		return cloneCounts(cached)
	}
	counts := p.buildCountsLocked(p.version)
	p.retainLocked(counts)
	return cloneCounts(counts)
}

// retainLocked stores one snapshot and evicts the oldest versions until the
// retained-version limit is satisfied. Callers must hold p.mu.
func (p *SearchFacetPlanner) retainLocked(counts FacetCounts) {
	p.counts[counts.Version] = counts
	for len(p.counts) > p.cfg.RetainedVersions {
		oldest := 0
		first := true
		for version := range p.counts {
			if first || version < oldest {
				oldest = version
				first = false
			}
		}
		delete(p.counts, oldest)
	}
}

// retainedVersionsLocked returns retained versions newest first.
// Callers must hold p.mu.
func (p *SearchFacetPlanner) retainedVersionsLocked() []int {
	versions := make([]int, 0, len(p.counts))
	for version := range p.counts {
		versions = append(versions, version)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(versions)))
	return versions
}

func selectedUnionLocked(facet *facetState, values []string) map[string]struct{} {
	allowed := make(map[string]struct{})
	for _, value := range values {
		for id := range facet.members[value] {
			allowed[id] = struct{}{}
		}
	}
	return allowed
}

func intersectSets(left, right map[string]struct{}) map[string]struct{} {
	if len(left) > len(right) {
		left, right = right, left
	}
	intersection := make(map[string]struct{}, len(left))
	for id := range left {
		if _, ok := right[id]; ok {
			intersection[id] = struct{}{}
		}
	}
	return intersection
}

func sameStringSet(current, candidate []string) bool {
	if len(current) != len(candidate) {
		return false
	}
	members := make(map[string]struct{}, len(current))
	for _, value := range current {
		members[value] = struct{}{}
	}
	for _, value := range candidate {
		if _, ok := members[value]; !ok {
			return false
		}
	}
	return true
}

func facetInfoLocked(facet *facetState) FacetInfo {
	valueIDs := make(map[string][]string, len(facet.values))
	for _, value := range facet.values {
		ids := cloneStrings(facet.items[value])
		sort.Strings(ids)
		valueIDs[value] = ids
	}
	return FacetInfo{
		Name:     facet.name,
		Values:   cloneStrings(facet.values),
		Retired:  facet.retired,
		ValueIDs: valueIDs,
	}
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneCounts(counts FacetCounts) FacetCounts {
	cloned := FacetCounts{Version: counts.Version}
	if len(counts.Entries) > 0 {
		cloned.Entries = make([]FacetCount, len(counts.Entries))
		copy(cloned.Entries, counts.Entries)
	}
	return cloned
}

func cloneResult(result SearchResult) SearchResult {
	return SearchResult{
		Version: result.Version,
		Total:   result.Total,
		ItemIDs: cloneStrings(result.ItemIDs),
	}
}
