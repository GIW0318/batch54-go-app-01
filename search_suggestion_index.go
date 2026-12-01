package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidTerm   = errors.New("invalid suggestion term")
	ErrInvalidPrefix = errors.New("invalid prefix")
	ErrInvalidWeight = errors.New("invalid suggestion weight")
	ErrTermNotFound  = errors.New("suggestion not found")
	ErrTermBlocked   = errors.New("suggestion term is blocked")
	ErrTermState     = errors.New("suggestion state conflict")
	ErrEntryLimit    = errors.New("suggestion entry limit reached")
	ErrPrefixTooLong = errors.New("prefix exceeds configured length")
	ErrBadSnapshot   = errors.New("malformed suggestion snapshot")
)

// Suggestion lifecycle states.
const (
	SuggestionStateActive    = "active"
	SuggestionStateCandidate = "candidate"
	SuggestionStateRetired   = "retired"
)

// Hard system limits enforced regardless of the supplied configuration.
const (
	defaultHalfLife  = 7 * 24 * time.Hour
	hardMaxPrefixLen = 12
	hardMaxPerPrefix = 20
	hardMaxEntries   = 500000
	snapshotVersion  = 1
)

// SuggestionConfig carries the decay and index limits.
type SuggestionConfig struct {
	HalfLife     time.Duration
	MaxPrefixLen int
	MaxPerPrefix int
	MaxEntries   int
	MinScore     float64
}

// Suggestion is one indexed search suggestion.
type Suggestion struct {
	Term        string
	Heat        float64
	State       string
	Blocked     bool
	SubmittedAt time.Time
	UpdatedAt   time.Time
}

type suggestionEntry struct {
	term        string
	heat        float64 // score at basis
	basis       time.Time
	state       string
	submittedAt time.Time
	updatedAt   time.Time
	inTrie      bool
}

type prefixNode struct {
	children map[rune]*prefixNode
	members  map[string]struct{}
}

type prefixTrie struct {
	root  *prefixNode
	count int
}

func newPrefixTrie() *prefixTrie {
	return &prefixTrie{root: &prefixNode{children: make(map[rune]*prefixNode)}}
}

// insert adds the term to every prefix node on its path.
func (t *prefixTrie) insert(term string) {
	node := t.root
	for _, r := range term {
		child := node.children[r]
		if child == nil {
			child = &prefixNode{
				children: make(map[rune]*prefixNode),
				members:  make(map[string]struct{}),
			}
			node.children[r] = child
			t.count++
		}
		node = child
		if node.members == nil {
			node.members = make(map[string]struct{})
		}
		node.members[term] = struct{}{}
	}
}

// remove drops the term from every path node and prunes nodes that become
// empty and leaf-like. It returns the number of reclaimed nodes.
func (t *prefixTrie) remove(term string) int {
	runes := []rune(term)
	path := make([]*prefixNode, 0, len(runes))
	node := t.root
	for _, r := range runes {
		next := node.children[r]
		if next == nil {
			return 0
		}
		node = next
		path = append(path, node)
	}

	reclaimed := 0
	for i := len(path) - 1; i >= 0; i-- {
		current := path[i]
		delete(current.members, term)
		if len(current.members) == 0 && len(current.children) == 0 {
			parent := t.root
			if i > 0 {
				parent = path[i-1]
			}
			delete(parent.children, runes[i])
			t.count--
			reclaimed++
		}
	}
	return reclaimed
}

func (t *prefixTrie) nodeAt(prefix string) *prefixNode {
	node := t.root
	for _, r := range prefix {
		node = node.children[r]
		if node == nil {
			return nil
		}
	}
	return node
}

// cleanup prunes any node left without members or children. It is safe to
// call repeatedly and returns the number of nodes reclaimed in this call.
func (t *prefixTrie) cleanup() int {
	reclaimed := 0
	var prune func(node *prefixNode) bool
	prune = func(node *prefixNode) bool {
		for r, child := range node.children {
			if prune(child) {
				delete(node.children, r)
				t.count--
				reclaimed++
			}
		}
		return node != t.root && len(node.members) == 0 && len(node.children) == 0
	}
	prune(t.root)
	return reclaimed
}

type snapshotFile struct {
	Version int             `json:"version"`
	Entries []snapshotEntry `json:"entries"`
	Blocks  []string        `json:"blocks"`
	Nodes   []snapshotNode  `json:"nodes"`
}

type snapshotEntry struct {
	Term        string    `json:"term"`
	Heat        float64   `json:"heat"`
	Basis       time.Time `json:"basis"`
	State       string    `json:"state"`
	SubmittedAt time.Time `json:"submitted_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type snapshotNode struct {
	Prefix  string   `json:"prefix"`
	Members []string `json:"members"`
}

func (t *prefixTrie) collectNodes() []snapshotNode {
	nodes := make([]snapshotNode, 0, t.count)
	var walk func(node *prefixNode, prefix string)
	walk = func(node *prefixNode, prefix string) {
		runes := make([]rune, 0, len(node.children))
		for r := range node.children {
			runes = append(runes, r)
		}
		sort.Slice(runes, func(i, j int) bool { return runes[i] < runes[j] })
		for _, r := range runes {
			child := node.children[r]
			childPrefix := prefix + string(r)
			members := make([]string, 0, len(child.members))
			for member := range child.members {
				members = append(members, member)
			}
			sort.Strings(members)
			nodes = append(nodes, snapshotNode{Prefix: childPrefix, Members: members})
			walk(child, childPrefix)
		}
	}
	walk(t.root, "")
	return nodes
}

// SearchSuggestionIndex owns suggestion entries, prefix nodes and blocks.
type SearchSuggestionIndex struct {
	mu      sync.Mutex
	cfg     SuggestionConfig
	now     time.Time
	entries map[string]*suggestionEntry
	blocks  map[string]struct{}
	trie    *prefixTrie
}

// NewSearchSuggestionIndex builds an empty index with the given limits.
func NewSearchSuggestionIndex(cfg SuggestionConfig) *SearchSuggestionIndex {
	cfg = normalizeConfig(cfg)
	return &SearchSuggestionIndex{
		cfg:     cfg,
		now:     time.Now(),
		entries: make(map[string]*suggestionEntry),
		blocks:  make(map[string]struct{}),
		trie:    newPrefixTrie(),
	}
}

func normalizeConfig(cfg SuggestionConfig) SuggestionConfig {
	if cfg.HalfLife <= 0 {
		cfg.HalfLife = defaultHalfLife
	}
	if cfg.MaxPrefixLen <= 0 {
		cfg.MaxPrefixLen = hardMaxPrefixLen
	}
	if cfg.MaxPrefixLen > hardMaxPrefixLen {
		cfg.MaxPrefixLen = hardMaxPrefixLen
	}
	if cfg.MaxPerPrefix <= 0 {
		cfg.MaxPerPrefix = hardMaxPerPrefix
	}
	if cfg.MaxPerPrefix > hardMaxPerPrefix {
		cfg.MaxPerPrefix = hardMaxPerPrefix
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = hardMaxEntries
	}
	if cfg.MaxEntries > hardMaxEntries {
		cfg.MaxEntries = hardMaxEntries
	}
	return cfg
}

// Config returns the decay and index limits.
func (s *SearchSuggestionIndex) Config() SuggestionConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the clock used for heat decay.
func (s *SearchSuggestionIndex) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func validWeight(weight float64) bool {
	return !math.IsNaN(weight) && !math.IsInf(weight, 0) && weight > 0
}

// decayScore applies continuous exponential half-life decay from the score
// basis time to now.
func decayScore(heat float64, basis, now time.Time, halfLife time.Duration) float64 {
	if halfLife <= 0 {
		return heat
	}
	elapsed := now.Sub(basis)
	if elapsed <= 0 {
		return heat
	}
	ratio := float64(elapsed) / float64(halfLife)
	return heat * math.Pow(0.5, ratio)
}

// blockedByAny reports whether the term is the blocked word itself or has a
// blocked word as a prefix (blocking a prefix hides every longer suggestion).
func blockedByAny(term string, blocks map[string]struct{}) bool {
	for blocked := range blocks {
		if strings.HasPrefix(term, blocked) {
			return true
		}
	}
	return false
}

func (s *SearchSuggestionIndex) toSuggestion(entry *suggestionEntry) Suggestion {
	return Suggestion{
		Term:        entry.term,
		Heat:        decayScore(entry.heat, entry.basis, s.now, s.cfg.HalfLife),
		State:       entry.state,
		Blocked:     false,
		SubmittedAt: entry.submittedAt,
		UpdatedAt:   entry.updatedAt,
	}
}

// SubmitSuggestion adds or re-weights one suggestion term.
func (s *SearchSuggestionIndex) SubmitSuggestion(term string, weight float64) (Suggestion, error) {
	if strings.TrimSpace(term) == "" {
		return Suggestion{}, ErrInvalidTerm
	}
	if !validWeight(weight) {
		return Suggestion{}, ErrInvalidWeight
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now
	if blockedByAny(term, s.blocks) {
		return Suggestion{}, ErrTermBlocked
	}

	if existing, ok := s.entries[term]; ok {
		if existing.state == SuggestionStateRetired {
			return Suggestion{}, ErrTermState
		}
		current := decayScore(existing.heat, existing.basis, now, s.cfg.HalfLife)
		existing.heat = current + weight
		existing.basis = now
		existing.updatedAt = now
		existing.state = SuggestionStateActive
		if !existing.inTrie {
			s.trie.insert(existing.term)
			existing.inTrie = true
		}
		return s.toSuggestion(existing), nil
	}

	if len(s.entries) >= s.cfg.MaxEntries {
		return Suggestion{}, ErrEntryLimit
	}

	entry := &suggestionEntry{
		term:        term,
		heat:        weight,
		basis:       now,
		state:       SuggestionStateActive,
		submittedAt: now,
		updatedAt:   now,
		inTrie:      true,
	}
	s.entries[term] = entry
	s.trie.insert(term)
	return s.toSuggestion(entry), nil
}

// QueryPrefix returns visible suggestions sharing the prefix, best first.
func (s *SearchSuggestionIndex) QueryPrefix(prefix string) ([]Suggestion, error) {
	if strings.TrimSpace(prefix) == "" {
		return nil, ErrInvalidPrefix
	}
	if utf8.RuneCountInString(prefix) > s.cfg.MaxPrefixLen {
		return nil, ErrPrefixTooLong
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	node := s.trie.nodeAt(prefix)
	if node == nil {
		return []Suggestion{}, nil
	}

	results := make([]Suggestion, 0, len(node.members))
	for term := range node.members {
		entry := s.entries[term]
		if entry == nil || !entry.inTrie || entry.state != SuggestionStateActive {
			continue
		}
		if blockedByAny(term, s.blocks) {
			continue
		}
		results = append(results, s.toSuggestion(entry))
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Heat != results[j].Heat {
			return results[i].Heat > results[j].Heat
		}
		return results[i].Term < results[j].Term
	})
	if len(results) > s.cfg.MaxPerPrefix {
		results = results[:s.cfg.MaxPerPrefix]
	}
	return results, nil
}

// BoostHeat adds an explicit heat increment to an existing term.
func (s *SearchSuggestionIndex) BoostHeat(term string, delta float64) (Suggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[term]
	if !ok {
		return Suggestion{}, ErrTermNotFound
	}
	if !validWeight(delta) {
		return Suggestion{}, ErrInvalidWeight
	}

	now := s.now
	current := decayScore(entry.heat, entry.basis, now, s.cfg.HalfLife)
	entry.heat = current + delta
	entry.basis = now
	entry.updatedAt = now

	if entry.state == SuggestionStateCandidate {
		entry.state = SuggestionStateActive
		if !entry.inTrie && !blockedByAny(entry.term, s.blocks) {
			s.trie.insert(entry.term)
			entry.inTrie = true
		}
	}
	return s.toSuggestion(entry), nil
}

// BlockTerm hides a term and every longer suggestion having it as a prefix.
// The block record, entry visibility and prefix nodes are updated in one
// critical section and emptied nodes are reclaimed immediately.
func (s *SearchSuggestionIndex) BlockTerm(term string) (int, error) {
	if strings.TrimSpace(term) == "" {
		return 0, ErrInvalidTerm
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.blocks[term]; exists {
		return 0, nil
	}
	s.blocks[term] = struct{}{}

	hidden := 0
	for _, entry := range s.entries {
		if entry.state == SuggestionStateActive && entry.inTrie && strings.HasPrefix(entry.term, term) {
			s.trie.remove(entry.term)
			entry.inTrie = false
			hidden++
		}
	}
	return hidden, nil
}

// UnblockTerm lifts a block without rebuilding retired or candidate entries.
func (s *SearchSuggestionIndex) UnblockTerm(term string) (int, error) {
	if strings.TrimSpace(term) == "" {
		return 0, ErrInvalidTerm
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.blocks[term]; !exists {
		return 0, nil
	}
	delete(s.blocks, term)

	restored := 0
	for _, entry := range s.entries {
		if entry.state != SuggestionStateActive || entry.inTrie {
			continue
		}
		if !strings.HasPrefix(entry.term, term) {
			continue
		}
		if blockedByAny(entry.term, s.blocks) {
			continue
		}
		s.trie.insert(entry.term)
		entry.inTrie = true
		restored++
	}
	return restored, nil
}

// Retire removes a term from the prefix index and reclaims empty nodes.
func (s *SearchSuggestionIndex) Retire(term string) (Suggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[term]
	if !ok {
		return Suggestion{}, ErrTermNotFound
	}
	if entry.state == SuggestionStateRetired {
		return Suggestion{}, ErrTermState
	}
	if blockedByAny(term, s.blocks) {
		return Suggestion{}, ErrTermBlocked
	}

	entry.state = SuggestionStateRetired
	entry.updatedAt = s.now
	if entry.inTrie {
		s.trie.remove(entry.term)
		entry.inTrie = false
	}
	return s.toSuggestion(entry), nil
}

// DecaySweep folds every active entry to the scan time and moves entries
// whose folded score is below MinScore to the candidate state.
func (s *SearchSuggestionIndex) DecaySweep(now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	moved := 0
	for _, entry := range s.entries {
		if entry.state != SuggestionStateActive {
			continue
		}
		folded := decayScore(entry.heat, entry.basis, now, s.cfg.HalfLife)
		if folded < s.cfg.MinScore {
			entry.heat = folded
			entry.basis = now
			entry.updatedAt = now
			entry.state = SuggestionStateCandidate
			if entry.inTrie {
				s.trie.remove(entry.term)
				entry.inTrie = false
			}
			moved++
		}
	}
	return moved, nil
}

// CleanupEmptyPrefixes reclaims prefix nodes that became empty.
func (s *SearchSuggestionIndex) CleanupEmptyPrefixes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trie.cleanup()
}

// SuggestionDetail returns one entry, including candidates and retired terms.
// Blocked terms are not exposed.
func (s *SearchSuggestionIndex) SuggestionDetail(term string) (Suggestion, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[term]
	if !ok {
		return Suggestion{}, false
	}
	if blockedByAny(term, s.blocks) {
		return Suggestion{}, false
	}
	return s.toSuggestion(entry), true
}

// PrefixNodeCount reports the number of live non-root prefix nodes.
func (s *SearchSuggestionIndex) PrefixNodeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trie.count
}

// Snapshot serialises entries, score bases, states, blocks and prefix nodes.
func (s *SearchSuggestionIndex) Snapshot() ([]byte, error) {
	s.mu.Lock()
	snap := snapshotFile{Version: snapshotVersion}

	entries := make([]snapshotEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		entries = append(entries, snapshotEntry{
			Term:        entry.term,
			Heat:        entry.heat,
			Basis:       entry.basis,
			State:       entry.state,
			SubmittedAt: entry.submittedAt,
			UpdatedAt:   entry.updatedAt,
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Term < entries[j].Term })
	snap.Entries = entries

	snap.Blocks = make([]string, 0, len(s.blocks))
	for blocked := range s.blocks {
		snap.Blocks = append(snap.Blocks, blocked)
	}
	sort.Strings(snap.Blocks)

	snap.Nodes = s.trie.collectNodes()
	s.mu.Unlock()

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the index content with a snapshot payload. A corrupt
// payload is rejected with ErrBadSnapshot and leaves the current index intact.
func (s *SearchSuggestionIndex) Restore(data []byte) error {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	entries := make(map[string]*suggestionEntry, len(snap.Entries))
	for _, item := range snap.Entries {
		if item.Term == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := entries[item.Term]; duplicate {
			return ErrBadSnapshot
		}
		switch item.State {
		case SuggestionStateActive, SuggestionStateCandidate, SuggestionStateRetired:
		default:
			return ErrBadSnapshot
		}
		if math.IsNaN(item.Heat) || math.IsInf(item.Heat, 0) || item.Heat < 0 {
			return ErrBadSnapshot
		}
		entries[item.Term] = &suggestionEntry{
			term:        item.Term,
			heat:        item.Heat,
			basis:       item.Basis,
			state:       item.State,
			submittedAt: item.SubmittedAt,
			updatedAt:   item.UpdatedAt,
		}
	}

	blocks := make(map[string]struct{}, len(snap.Blocks))
	for _, blocked := range snap.Blocks {
		if strings.TrimSpace(blocked) == "" {
			return ErrBadSnapshot
		}
		blocks[blocked] = struct{}{}
	}

	trie := newPrefixTrie()
	for _, entry := range entries {
		entry.inTrie = false
		if entry.state == SuggestionStateActive && !blockedByAny(entry.term, blocks) {
			trie.insert(entry.term)
			entry.inTrie = true
		}
	}

	s.mu.Lock()
	s.entries = entries
	s.blocks = blocks
	s.trie = trie
	s.mu.Unlock()
	return nil
}
