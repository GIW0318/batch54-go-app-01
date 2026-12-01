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

const (
	defaultMaxDepth   = 4
	defaultMaxResults = 50
	snapshotVersion   = 1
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

// snapshotFile is the on-disk JSON envelope for relation snapshots.
type snapshotFile struct {
	Version   int                `json:"version"`
	Relations []snapshotRelation `json:"relations"`
}

type snapshotRelation struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// SearchSynonymExpansion owns the directed synonym relations and expansions.
//
// mu guards the relation adjacency map and the clock. Expansion takes a shared
// read lock for its whole layered walk, so several expansions run in parallel
// while relation mutations take the exclusive lock and stay mutually exclusive
// with every expansion. lastMu guards the per-word expansion history.
type SearchSynonymExpansion struct {
	cfg ExpansionConfig

	mu  sync.RWMutex
	adj map[string]map[string]struct{}
	now time.Time

	lastMu sync.Mutex
	last   map[string]ExpansionResult
}

// NewSearchSynonymExpansion builds an empty relation set with the given budgets.
func NewSearchSynonymExpansion(cfg ExpansionConfig) *SearchSynonymExpansion {
	return &SearchSynonymExpansion{
		cfg:  cfg,
		adj:  make(map[string]map[string]struct{}),
		now:  time.Now(),
		last: make(map[string]ExpansionResult),
	}
}

// Config returns the budgets the expansion set was built with.
func (s *SearchSynonymExpansion) Config() ExpansionConfig {
	return s.cfg
}

// SetNow moves the clock recorded on expansions.
func (s *SearchSynonymExpansion) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

func isBlankWord(word string) bool {
	return strings.TrimSpace(word) == ""
}

func (s *SearchSynonymExpansion) effectiveMaxDepth() int {
	if s.cfg.MaxDepth > 0 {
		return s.cfg.MaxDepth
	}
	return defaultMaxDepth
}

func (s *SearchSynonymExpansion) effectiveMaxResults() int {
	if s.cfg.MaxResults > 0 {
		return s.cfg.MaxResults
	}
	return defaultMaxResults
}

// AddRelation records one directed synonym relation.
func (s *SearchSynonymExpansion) AddRelation(from, to string) error {
	if isBlankWord(from) || isBlankWord(to) {
		return ErrInvalidWord
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	targets, ok := s.adj[from]
	if !ok {
		targets = make(map[string]struct{})
		s.adj[from] = targets
	}
	if _, exists := targets[to]; exists {
		return ErrRelationExists
	}
	if s.cfg.MaxRelations > 0 && s.relationCountLocked() >= s.cfg.MaxRelations {
		return ErrRelationLimit
	}
	targets[to] = struct{}{}
	return nil
}

// RemoveRelation drops one directed synonym relation.
func (s *SearchSynonymExpansion) RemoveRelation(from, to string) error {
	if isBlankWord(from) || isBlankWord(to) {
		return ErrInvalidWord
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	targets, ok := s.adj[from]
	if !ok {
		return ErrRelationNotFound
	}
	if _, exists := targets[to]; !exists {
		return ErrRelationNotFound
	}

	delete(targets, to)
	if len(targets) == 0 {
		delete(s.adj, from)
	}
	return nil
}

// RelationExists reports whether a directed relation is present.
func (s *SearchSynonymExpansion) RelationExists(from, to string) (bool, error) {
	if isBlankWord(from) || isBlankWord(to) {
		return false, ErrInvalidWord
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	targets, ok := s.adj[from]
	if !ok {
		return false, nil
	}
	_, exists := targets[to]
	return exists, nil
}

// Outgoing lists the direct neighbors of a word in dictionary order.
// A word without neighbors yields an empty (non-nil) slice, not an error.
func (s *SearchSynonymExpansion) Outgoing(word string) ([]string, error) {
	if isBlankWord(word) {
		return nil, ErrInvalidWord
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return sortedNeighbors(s.adj[word]), nil
}

// Expand propagates from one word layer by layer under the configured budgets.
func (s *SearchSynonymExpansion) Expand(word string) (ExpansionResult, error) {
	if isBlankWord(word) {
		return ExpansionResult{}, ErrInvalidWord
	}

	s.mu.RLock()
	now := s.now
	maxDepth := s.effectiveMaxDepth()
	maxResults := s.effectiveMaxResults()

	// Single consistent read of the relation set for this expansion. The shared
	// lock is held for the whole walk, so mutation and expansion never overlap
	// while several expansions may run concurrently.
	visited := make(map[string]struct{})
	visited[word] = struct{}{}
	cycleSet := make(map[string]struct{})

	nodes := make([]ExpansionNode, 0)
	frontier := []string{word}

	budgetHit := false
	budgetLayer := 0
	completedLayers := true

	for depth := 1; depth <= maxDepth; depth++ {
		// candidateVia records the deterministic first parent that reached a
		// word while parents and neighbors are both visited in dictionary order.
		candidateVia := make(map[string]string)
		candidates := make([]string, 0)

		for _, parent := range frontier {
			for _, neighbor := range sortedNeighbors(s.adj[parent]) {
				if _, seen := visited[neighbor]; seen {
					// The edge points at an already visited word: stop that
					// branch and report the back-reference as a cycle word.
					cycleSet[neighbor] = struct{}{}
					continue
				}
				visited[neighbor] = struct{}{}
				candidateVia[neighbor] = parent
				candidates = append(candidates, neighbor)
			}
		}

		if len(candidates) == 0 {
			// No new layer to advance into; the walk finishes on its own.
			completedLayers = false
			break
		}

		sort.Strings(candidates)

		remaining := maxResults - len(nodes)
		if len(candidates) > remaining {
			// Budget fills inside this layer: keep the lexicographically
			// smallest prefix so every shallower layer stays complete.
			if remaining > 0 {
				for _, candidate := range candidates[:remaining] {
					nodes = append(nodes, ExpansionNode{
						Word:  candidate,
						Depth: depth,
						Via:   candidateVia[candidate],
					})
				}
			}
			budgetHit = true
			budgetLayer = depth
			break
		}

		for _, candidate := range candidates {
			nodes = append(nodes, ExpansionNode{
				Word:  candidate,
				Depth: depth,
				Via:   candidateVia[candidate],
			})
		}
		frontier = candidates
	}

	depthLimited := !budgetHit && completedLayers && hasOutgoing(s.adj, frontier)

	reason := ExpansionReasonNone
	truncatedAt := 0
	switch {
	case budgetHit:
		// Budget has top priority over both depth and cycle signals.
		reason = ExpansionReasonBudget
		truncatedAt = budgetLayer
	case depthLimited:
		reason = ExpansionReasonDepth
		truncatedAt = maxDepth
	case len(cycleSet) > 0:
		reason = ExpansionReasonCycle
	}

	// Contracted output order: layer ascending, word ascending within a layer.
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Depth != nodes[j].Depth {
			return nodes[i].Depth < nodes[j].Depth
		}
		return nodes[i].Word < nodes[j].Word
	})

	visitedWords := make([]string, 0, len(visited))
	for visitedWord := range visited {
		visitedWords = append(visitedWords, visitedWord)
	}
	sort.Strings(visitedWords)

	cycleWords := make([]string, 0, len(cycleSet))
	for cycleWord := range cycleSet {
		cycleWords = append(cycleWords, cycleWord)
	}
	sort.Strings(cycleWords)

	result := ExpansionResult{
		Word:        word,
		Nodes:       nodes,
		Visited:     visitedWords,
		CycleWords:  cycleWords,
		Reason:      reason,
		TruncatedAt: truncatedAt,
		ExpandedAt:  now,
	}

	s.mu.RUnlock()

	s.lastMu.Lock()
	s.last[word] = result
	s.lastMu.Unlock()

	return result, nil
}

// TruncationReason reports why the last expansion of a word stopped early.
func (s *SearchSynonymExpansion) TruncationReason(word string) (string, error) {
	s.lastMu.Lock()
	defer s.lastMu.Unlock()

	result, ok := s.last[word]
	if !ok {
		return "", ErrNoExpansion
	}
	return result.Reason, nil
}

// LastExpansion returns the last recorded expansion of a word.
func (s *SearchSynonymExpansion) LastExpansion(word string) (ExpansionResult, bool) {
	s.lastMu.Lock()
	defer s.lastMu.Unlock()

	result, ok := s.last[word]
	return result, ok
}

// RelationCount counts the directed relations currently stored.
func (s *SearchSynonymExpansion) RelationCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.relationCountLocked()
}

func (s *SearchSynonymExpansion) relationCountLocked() int {
	total := 0
	for _, targets := range s.adj {
		total += len(targets)
	}
	return total
}

// WordCount counts the distinct words currently participating in a relation.
func (s *SearchSynonymExpansion) WordCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	words := make(map[string]struct{})
	for from, targets := range s.adj {
		words[from] = struct{}{}
		for to := range targets {
			words[to] = struct{}{}
		}
	}
	return len(words)
}

// Snapshot serialises the relation set for recovery.
func (s *SearchSynonymExpansion) Snapshot() ([]byte, error) {
	s.mu.RLock()
	relations := make([]snapshotRelation, 0, s.relationCountLocked())
	for from, targets := range s.adj {
		for to := range targets {
			relations = append(relations, snapshotRelation{From: from, To: to})
		}
	}
	s.mu.RUnlock()

	sort.Slice(relations, func(i, j int) bool {
		if relations[i].From != relations[j].From {
			return relations[i].From < relations[j].From
		}
		return relations[i].To < relations[j].To
	})

	payload, err := json.Marshal(snapshotFile{Version: snapshotVersion, Relations: relations})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// Restore replaces the relation set with a snapshot payload. A corrupt payload
// returns ErrBadSnapshot and leaves the existing relations untouched.
func (s *SearchSynonymExpansion) Restore(data []byte) error {
	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	next := make(map[string]map[string]struct{})
	seenEdge := make(map[[2]string]struct{})
	for _, edge := range payload.Relations {
		if isBlankWord(edge.From) || isBlankWord(edge.To) {
			return ErrBadSnapshot
		}
		key := [2]string{edge.From, edge.To}
		if _, duplicate := seenEdge[key]; duplicate {
			continue
		}
		seenEdge[key] = struct{}{}
		targets, ok := next[edge.From]
		if !ok {
			targets = make(map[string]struct{})
			next[edge.From] = targets
		}
		targets[edge.To] = struct{}{}
	}

	s.mu.Lock()
	s.adj = next
	s.mu.Unlock()
	return nil
}

func sortedNeighbors(targets map[string]struct{}) []string {
	neighbors := make([]string, 0, len(targets))
	for neighbor := range targets {
		neighbors = append(neighbors, neighbor)
	}
	sort.Strings(neighbors)
	return neighbors
}

func hasOutgoing(adj map[string]map[string]struct{}, words []string) bool {
	for _, word := range words {
		if len(adj[word]) > 0 {
			return true
		}
	}
	return false
}
