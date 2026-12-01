package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey              = errors.New("invalid cache key")
	ErrInvalidValue            = errors.New("invalid cache value")
	ErrInvalidDependency       = errors.New("invalid dependency key")
	ErrKeyNotFound             = errors.New("cache key not found")
	ErrEntryLimit              = errors.New("cache entry limit reached")
	ErrDependencyLimitExceeded = errors.New("dependency limit exceeded")
	ErrDependencyDepthExceeded = errors.New("dependency depth exceeded")
	ErrDependencyCycle         = errors.New("dependency cycle detected")
	ErrBadSnapshot             = errors.New("malformed dependency graph snapshot")
)

// Cache entry states.
const (
	EntryValid       = "valid"
	EntryInvalidated = "invalidated"
)

const (
	defaultMaxDepth        = 8
	defaultMaxEntries      = 64
	defaultMaxDependencies = 8

	snapshotFormat  = "gsb/batch54-go-app-cache-05/cache-dependency-invalidation-graph"
	snapshotVersion = 1
)

// DependencyConfig carries the hard limits of the dependency graph.
type DependencyConfig struct {
	MaxDepth        int
	MaxEntries      int
	MaxDependencies int
}

// CacheEntry is one cached value together with its invalidation state.
type CacheEntry struct {
	Key           string
	Value         string
	State         string
	StoredAt      time.Time
	InvalidatedAt time.Time
	InvalidatedBy string
}

// DependencyInfo describes the direct edges around one key.
type DependencyInfo struct {
	Key          string
	Dependencies []string
	Dependents   []string
	Depth        int
}

// InvalidateResult reports one single-root invalidation.
type InvalidateResult struct {
	Key            string
	Invalidated    []string
	AlreadyInvalid []string
}

// BatchResult reports one multi-root invalidation.
type BatchResult struct {
	Requested      []string
	Invalidated    []string
	AlreadyInvalid []string
}

// InvalidationRecord is one appended entry transition.
type InvalidationRecord struct {
	Key           string
	Cause         string
	Distance      int
	InvalidatedAt time.Time
}

// GraphStats summarises the dependency graph and the cache entries.
type GraphStats struct {
	Nodes          int
	Edges          int
	ValidEntries   int
	InvalidEntries int
}

// snapshotPayload is the on-disk/bytes representation of the whole graph.
type snapshotPayload struct {
	Format  string               `json:"format"`
	Version int                  `json:"version"`
	Now     time.Time            `json:"now"`
	Entries []CacheEntry         `json:"entries"`
	Edges   []snapshotEdge       `json:"edges"`
	Log     []InvalidationRecord `json:"log"`
}

type snapshotEdge struct {
	Key  string   `json:"key"`
	Deps []string `json:"deps"`
}

// cascadePlan is the deterministic layered traversal result for one or more
// entry keys.
type cascadePlan struct {
	order []string
	dist  map[string]int
	cause map[string]string
}

// CacheDependencyInvalidationGraph tracks entry dependencies and cascades invalidation.
//
// Entries (cache values) and graph nodes (dependency vertices) are maintained
// separately: a dependency may reference a key that currently has no entry, and
// an entry may exist without any dependency edge. Every mutating or exporting
// operation runs under the same mutex so that declarations, traversals,
// commits and restores are observed as atomic operations.
type CacheDependencyInvalidationGraph struct {
	mu         sync.Mutex
	cfg        DependencyConfig
	now        time.Time
	entries    map[string]CacheEntry
	edges      map[string][]string
	nodes      map[string]struct{}
	dependents map[string]map[string]struct{}
	log        []InvalidationRecord
}

// NewCacheDependencyInvalidationGraph builds an empty graph with the given limits.
// Zero-valued limits fall back to the module defaults so a bare config keeps
// the hard tops used by the test harness.
func NewCacheDependencyInvalidationGraph(cfg DependencyConfig) *CacheDependencyInvalidationGraph {
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = defaultMaxDepth
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultMaxEntries
	}
	if cfg.MaxDependencies <= 0 {
		cfg.MaxDependencies = defaultMaxDependencies
	}
	return &CacheDependencyInvalidationGraph{
		cfg:        cfg,
		now:        time.Now(),
		entries:    make(map[string]CacheEntry),
		edges:      make(map[string][]string),
		nodes:      make(map[string]struct{}),
		dependents: make(map[string]map[string]struct{}),
	}
}

// Config returns the limits the graph was built with.
func (g *CacheDependencyInvalidationGraph) Config() DependencyConfig {
	return g.cfg
}

// SetNow moves the clock used for entry and invalidation timestamps.
func (g *CacheDependencyInvalidationGraph) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// PutEntry stores a valid cache entry, replacing any previous record.
func (g *CacheDependencyInvalidationGraph) PutEntry(key, value string) (CacheEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(key) {
		return CacheEntry{}, ErrInvalidKey
	}
	if isBlank(value) {
		return CacheEntry{}, ErrInvalidValue
	}
	if _, exists := g.entries[key]; !exists && len(g.entries) >= g.cfg.MaxEntries {
		return CacheEntry{}, ErrEntryLimit
	}

	entry := CacheEntry{
		Key:      key,
		Value:    value,
		State:    EntryValid,
		StoredAt: g.now,
	}
	g.entries[key] = entry
	return entry, nil
}

// SetDependencies replaces the direct dependencies of one key.
func (g *CacheDependencyInvalidationGraph) SetDependencies(key string, deps []string) (DependencyInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(key) {
		return DependencyInfo{}, ErrInvalidKey
	}
	for _, dep := range deps {
		if isBlank(dep) {
			return DependencyInfo{}, ErrInvalidDependency
		}
	}

	cleaned := sortedUnique(deps)
	if len(cleaned) > g.cfg.MaxDependencies {
		return DependencyInfo{}, ErrDependencyLimitExceeded
	}

	// Validate against a candidate graph so a rejected declaration never lands.
	candidate := make(map[string][]string, len(g.edges)+1)
	for existingKey, existingDeps := range g.edges {
		candidate[existingKey] = append([]string(nil), existingDeps...)
	}
	candidate[key] = append([]string{}, cleaned...)

	if hasCycle(candidate) {
		return DependencyInfo{}, ErrDependencyCycle
	}
	depths := longestDepths(candidate)
	for _, depth := range depths {
		if depth > g.cfg.MaxDepth {
			return DependencyInfo{}, ErrDependencyDepthExceeded
		}
	}

	g.replaceDependenciesLocked(key, cleaned)

	return DependencyInfo{
		Key:          key,
		Dependencies: append([]string{}, cleaned...),
		Dependents:   sortedStringSet(g.dependents[key]),
		Depth:        depths[key],
	}, nil
}

// Dependencies lists the direct dependencies of one key in ascending order.
func (g *CacheDependencyInvalidationGraph) Dependencies(key string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.knownLocked(key) {
		return nil, ErrKeyNotFound
	}
	return append([]string{}, g.edges[key]...), nil
}

// Dependents lists the direct dependents of one key in ascending order.
func (g *CacheDependencyInvalidationGraph) Dependents(key string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.knownLocked(key) {
		return nil, ErrKeyNotFound
	}
	return sortedStringSet(g.dependents[key]), nil
}

// Depth returns the longest dependency chain length of one key.
func (g *CacheDependencyInvalidationGraph) Depth(key string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.knownLocked(key) {
		return 0, ErrKeyNotFound
	}
	return longestDepths(g.edges)[key], nil
}

// Entry returns a valid cache entry; invalidated entries count as a miss.
func (g *CacheDependencyInvalidationGraph) Entry(key string) (CacheEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.entries[key]
	if !ok || entry.State != EntryValid {
		return CacheEntry{}, false
	}
	return entry, true
}

// EntryState returns the stored record of one key even after invalidation.
func (g *CacheDependencyInvalidationGraph) EntryState(key string) (CacheEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.entries[key]
	return entry, ok
}

// Entries lists all entry records in ascending key order.
func (g *CacheDependencyInvalidationGraph) Entries() []CacheEntry {
	g.mu.Lock()
	defer g.mu.Unlock()

	keys := make([]string, 0, len(g.entries))
	for key := range g.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	entries := make([]CacheEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, g.entries[key])
	}
	return entries
}

// Invalidate cascades invalidation from one root key to its dependents.
func (g *CacheDependencyInvalidationGraph) Invalidate(key string) (InvalidateResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(key) {
		return InvalidateResult{}, ErrInvalidKey
	}
	if !g.knownLocked(key) {
		return InvalidateResult{}, ErrKeyNotFound
	}

	plan := g.cascadePlanLocked([]string{key})
	invalidated, alreadyInvalid := g.commitCascadeLocked(plan, g.now)

	return InvalidateResult{
		Key:            key,
		Invalidated:    invalidated,
		AlreadyInvalid: alreadyInvalid,
	}, nil
}

// InvalidateBatch cascades invalidation from several root keys at once.
func (g *CacheDependencyInvalidationGraph) InvalidateBatch(keys []string) (BatchResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(keys) == 0 {
		return BatchResult{}, ErrInvalidKey
	}
	for _, key := range keys {
		if isBlank(key) {
			return BatchResult{}, ErrInvalidKey
		}
	}

	// Dedup and sort the requested roots before any validation or traversal.
	roots := sortedUnique(keys)
	for _, root := range roots {
		if !g.knownLocked(root) {
			return BatchResult{}, ErrKeyNotFound
		}
	}

	// The plan is fully computed before a single state mutation, so a rejected
	// batch can never leave a half-invalidated graph.
	plan := g.cascadePlanLocked(roots)
	invalidated, alreadyInvalid := g.commitCascadeLocked(plan, g.now)

	return BatchResult{
		Requested:      roots,
		Invalidated:    invalidated,
		AlreadyInvalid: alreadyInvalid,
	}, nil
}

// InvalidationLog lists the appended entry transitions in order.
func (g *CacheDependencyInvalidationGraph) InvalidationLog() []InvalidationRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	records := make([]InvalidationRecord, len(g.log))
	copy(records, g.log)
	return records
}

// Stats summarises the graph nodes, edges and entry states.
func (g *CacheDependencyInvalidationGraph) Stats() GraphStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GraphStats{Nodes: len(g.nodes)}
	for _, deps := range g.edges {
		stats.Edges += len(deps)
	}
	for _, entry := range g.entries {
		switch entry.State {
		case EntryValid:
			stats.ValidEntries++
		case EntryInvalidated:
			stats.InvalidEntries++
		}
	}
	return stats
}

// Snapshot serialises entries, dependency edges and invalidation records.
func (g *CacheDependencyInvalidationGraph) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Now:     g.now,
		Entries: g.entriesSortedLocked(),
		Edges:   make([]snapshotEdge, 0, len(g.edges)),
		Log:     g.logCopyLocked(),
	}

	edgeKeys := make([]string, 0, len(g.edges))
	for key := range g.edges {
		edgeKeys = append(edgeKeys, key)
	}
	sort.Strings(edgeKeys)
	for _, key := range edgeKeys {
		payload.Edges = append(payload.Edges, snapshotEdge{
			Key:  key,
			Deps: append([]string{}, g.edges[key]...),
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the graph contents with a snapshot payload.
//
// The payload is decoded and validated into local state first; the live graph
// is swapped only after every check passes, so a corrupt payload leaves the
// current graph untouched.
func (g *CacheDependencyInvalidationGraph) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	entries := make(map[string]CacheEntry, len(payload.Entries))
	for _, entry := range payload.Entries {
		if isBlank(entry.Key) {
			return ErrBadSnapshot
		}
		if _, duplicated := entries[entry.Key]; duplicated {
			return ErrBadSnapshot
		}
		if entry.State != EntryValid && entry.State != EntryInvalidated {
			return ErrBadSnapshot
		}
		entries[entry.Key] = entry
	}

	edges := make(map[string][]string, len(payload.Edges))
	nodes := make(map[string]struct{})
	dependents := make(map[string]map[string]struct{})
	for _, edge := range payload.Edges {
		if isBlank(edge.Key) {
			return ErrBadSnapshot
		}
		for _, dep := range edge.Deps {
			if isBlank(dep) {
				return ErrBadSnapshot
			}
		}
		if _, duplicated := edges[edge.Key]; duplicated {
			return ErrBadSnapshot
		}

		deps := sortedUnique(edge.Deps)
		edges[edge.Key] = deps
		nodes[edge.Key] = struct{}{}
		for _, dep := range deps {
			nodes[dep] = struct{}{}
			reverse := dependents[dep]
			if reverse == nil {
				reverse = make(map[string]struct{})
				dependents[dep] = reverse
			}
			reverse[edge.Key] = struct{}{}
		}
	}

	for _, record := range payload.Log {
		if isBlank(record.Key) || isBlank(record.Cause) {
			return ErrBadSnapshot
		}
	}

	// A cyclic or otherwise invalid edge set cannot be restored.
	if hasCycle(edges) {
		return ErrBadSnapshot
	}

	log := make([]InvalidationRecord, len(payload.Log))
	copy(log, payload.Log)

	// Atomic swap: all candidate state was built and validated locally.
	g.entries = entries
	g.edges = edges
	g.nodes = nodes
	g.dependents = dependents
	g.log = log
	if !payload.Now.IsZero() {
		g.now = payload.Now
	}
	return nil
}

// knownLocked reports whether a key is either a graph vertex or a stored entry.
func (g *CacheDependencyInvalidationGraph) knownLocked(key string) bool {
	if _, ok := g.nodes[key]; ok {
		return true
	}
	_, ok := g.entries[key]
	return ok
}

// replaceDependenciesLocked swaps one key's outgoing edges and repairs the
// reverse dependent index. Caller must hold g.mu.
func (g *CacheDependencyInvalidationGraph) replaceDependenciesLocked(key string, deps []string) {
	for _, oldDep := range g.edges[key] {
		if reverse := g.dependents[oldDep]; reverse != nil {
			delete(reverse, key)
			if len(reverse) == 0 {
				delete(g.dependents, oldDep)
			}
		}
	}

	stored := append([]string{}, deps...)
	g.edges[key] = stored
	g.nodes[key] = struct{}{}
	for _, dep := range stored {
		g.nodes[dep] = struct{}{}
		reverse := g.dependents[dep]
		if reverse == nil {
			reverse = make(map[string]struct{})
			g.dependents[dep] = reverse
		}
		reverse[key] = struct{}{}
	}
}

// cascadePlanLocked merges traversals from sorted unique roots along reverse
// edges. Distance is the shortest distance to any root; when several roots
// reach a node at that same distance, the smallest root key is the cause.
// Caller must hold g.mu.
func (g *CacheDependencyInvalidationGraph) cascadePlanLocked(roots []string) cascadePlan {
	dist := make(map[string]int)
	cause := make(map[string]string)

	for _, root := range roots {
		rootDistances := g.bfsDependentsLocked(root)
		for node, distance := range rootDistances {
			bestDistance, seen := dist[node]
			if !seen || distance < bestDistance ||
				(distance == bestDistance && root < cause[node]) {
				dist[node] = distance
				cause[node] = root
			}
		}
	}

	order := make([]string, 0, len(dist))
	for node := range dist {
		order = append(order, node)
	}
	sort.Slice(order, func(i, j int) bool {
		if dist[order[i]] != dist[order[j]] {
			return dist[order[i]] < dist[order[j]]
		}
		return order[i] < order[j]
	})

	return cascadePlan{order: order, dist: dist, cause: cause}
}

// bfsDependentsLocked walks reverse edges (key -> direct dependents) with a
// level-order BFS and returns shortest distances from root.
// Caller must hold g.mu.
func (g *CacheDependencyInvalidationGraph) bfsDependentsLocked(root string) map[string]int {
	distance := map[string]int{root: 0}
	queue := []string{root}

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		nextDistance := distance[current] + 1

		for _, dependent := range sortedStringSet(g.dependents[current]) {
			if _, visited := distance[dependent]; visited {
				continue
			}
			distance[dependent] = nextDistance
			queue = append(queue, dependent)
		}
	}
	return distance
}

// commitCascadeLocked transitions every valid entry in the plan to invalidated
// and appends exactly one record per transition. Already-invalid entries are
// listed but never rewritten. Caller must hold g.mu.
func (g *CacheDependencyInvalidationGraph) commitCascadeLocked(plan cascadePlan, now time.Time) (invalidated []string, alreadyInvalid []string) {
	invalidated = make([]string, 0)
	alreadyInvalid = make([]string, 0)

	for _, key := range plan.order {
		entry, exists := g.entries[key]
		if !exists {
			continue
		}

		switch entry.State {
		case EntryValid:
			entry.State = EntryInvalidated
			entry.InvalidatedAt = now
			entry.InvalidatedBy = plan.cause[key]
			g.entries[key] = entry

			g.log = append(g.log, InvalidationRecord{
				Key:           key,
				Cause:         plan.cause[key],
				Distance:      plan.dist[key],
				InvalidatedAt: now,
			})
			invalidated = append(invalidated, key)
		case EntryInvalidated:
			alreadyInvalid = append(alreadyInvalid, key)
		}
	}
	return invalidated, alreadyInvalid
}

func (g *CacheDependencyInvalidationGraph) entriesSortedLocked() []CacheEntry {
	keys := make([]string, 0, len(g.entries))
	for key := range g.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	entries := make([]CacheEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, g.entries[key])
	}
	return entries
}

func (g *CacheDependencyInvalidationGraph) logCopyLocked() []InvalidationRecord {
	records := make([]InvalidationRecord, len(g.log))
	copy(records, g.log)
	return records
}

func isBlank(key string) bool {
	return strings.TrimSpace(key) == ""
}

// sortedUnique deduplicates keys and returns them in ascending order.
func sortedUnique(keys []string) []string {
	seen := make(map[string]struct{}, len(keys))
	unique := make([]string, 0, len(keys))
	for _, key := range keys {
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, key)
	}
	sort.Strings(unique)
	return unique
}

func sortedStringSet(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// graphNodes returns every vertex referenced by the edge map.
func graphNodes(edges map[string][]string) map[string]struct{} {
	nodes := make(map[string]struct{})
	for key, deps := range edges {
		nodes[key] = struct{}{}
		for _, dep := range deps {
			nodes[dep] = struct{}{}
		}
	}
	return nodes
}

// hasCycle reports whether the dependency edge map contains a directed cycle
// along key -> dependency edges.
func hasCycle(edges map[string][]string) bool {
	const (
		unvisited = iota
		inStack
		done
	)

	color := make(map[string]int)
	var visit func(string) bool
	visit = func(node string) bool {
		color[node] = inStack
		for _, dep := range edges[node] {
			switch color[dep] {
			case inStack:
				return true
			case unvisited:
				if visit(dep) {
					return true
				}
			}
		}
		color[node] = done
		return false
	}

	for node := range graphNodes(edges) {
		if color[node] == unvisited && visit(node) {
			return true
		}
	}
	return false
}

// longestDepths returns the longest dependency-chain depth for every graph
// node; nodes without outgoing dependencies have depth zero. The edge map is
// expected to be acyclic.
func longestDepths(edges map[string][]string) map[string]int {
	memo := make(map[string]int)
	var depth func(string) int
	depth = func(node string) int {
		if cached, ok := memo[node]; ok {
			return cached
		}
		best := 0
		for _, dep := range edges[node] {
			if candidate := depth(dep) + 1; candidate > best {
				best = candidate
			}
		}
		memo[node] = best
		return best
	}

	for node := range graphNodes(edges) {
		depth(node)
	}
	return memo
}
