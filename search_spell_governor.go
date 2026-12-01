package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTerm       = errors.New("invalid search term")
	ErrInvalidFrequency  = errors.New("invalid dictionary frequency")
	ErrProtectedExists   = errors.New("protected word already registered")
	ErrProtectedNotFound = errors.New("protected word not found")
	ErrProtectedLimit    = errors.New("protected word limit reached")
	ErrNoCandidates      = errors.New("no candidates for term")
	ErrCandidateNotFound = errors.New("candidate not found for term")
)

// Candidate confidence levels.
const (
	LevelHigh   = "high"
	LevelMedium = "medium"
	LevelLow    = "low"
)

// Query states.
const (
	QueryStateOriginal    = "original"
	QueryStateSuggested   = "suggested"
	QueryStateCorrected   = "corrected"
	QueryStateKept        = "kept"
	QueryStateProtected   = "protected"
	QueryStateNoCandidate = "no_candidate"
)

// Sorting grades mirror the confidence tiers. Feedback demotion moves a
// candidate down these sorting grades without rewriting its immutable Level.
const (
	gradeHigh = iota
	gradeMedium
	gradeLow
)

// SpellConfig carries the limits and thresholds of the spell governor.
type SpellConfig struct {
	MaxCandidates     int
	MaxProtectedWords int
	HighFrequencyTop  int
	FeedbackWindow    time.Duration
	RejectThreshold   int
}

// Candidate is one spelling suggestion for a submitted term.
type Candidate struct {
	Term         string
	EditDistance int
	Frequency    int
	Level        string
	Rank         int
	AutoReplace  bool
	Rejected     int
	RankShift    int
}

// QueryResult is the latest suggestion state of one submitted term.
type QueryResult struct {
	Term         string
	State        string
	Protected    bool
	Candidates   []Candidate
	Corrected    string
	AutoReplaced bool
}

// FeedbackSummary aggregates the feedback recorded for one term.
type FeedbackSummary struct {
	Term           string
	Adopted        int
	Rejected       int
	LastFeedbackAt time.Time
}

type feedbackEvent struct {
	term      string
	candidate string
	adopted   bool
	at        time.Time
}

// SearchSpellGovernor owns the dictionary, protected words and feedback ledger.
type SearchSpellGovernor struct {
	mu sync.Mutex

	cfg        SpellConfig
	now        time.Time
	dictionary map[string]int
	protected  map[string]bool
	results    map[string]QueryResult
	feedback   []feedbackEvent
}

// NewSearchSpellGovernor builds an empty governor with the given thresholds.
func NewSearchSpellGovernor(cfg SpellConfig) *SearchSpellGovernor {
	if cfg.MaxCandidates <= 0 {
		cfg.MaxCandidates = 8
	}
	if cfg.MaxProtectedWords <= 0 {
		cfg.MaxProtectedWords = 100000
	}
	if cfg.HighFrequencyTop <= 0 {
		cfg.HighFrequencyTop = 100
	}
	if cfg.FeedbackWindow <= 0 {
		cfg.FeedbackWindow = 30 * 24 * time.Hour
	}
	if cfg.RejectThreshold <= 0 {
		cfg.RejectThreshold = 3
	}
	return &SearchSpellGovernor{
		cfg:        cfg,
		dictionary: make(map[string]int),
		protected:  make(map[string]bool),
		results:    make(map[string]QueryResult),
	}
}

// Config returns the thresholds the governor was built with.
func (g *SearchSpellGovernor) Config() SpellConfig {
	return g.cfg
}

// SetNow fixes the clock used for feedback windows.
func (g *SearchSpellGovernor) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// AddDictionaryWord inserts or updates one dictionary term and its frequency.
func (g *SearchSpellGovernor) AddDictionaryWord(term string, frequency int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(term) == "" {
		return ErrInvalidTerm
	}
	if frequency <= 0 {
		return ErrInvalidFrequency
	}
	g.dictionary[term] = frequency
	return nil
}

// DictionarySize returns the number of dictionary terms.
func (g *SearchSpellGovernor) DictionarySize() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.dictionary)
}

// RegisterProtected marks a term as never correctable.
func (g *SearchSpellGovernor) RegisterProtected(word string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(word) == "" {
		return ErrInvalidTerm
	}
	if g.protected[word] {
		return ErrProtectedExists
	}
	if len(g.protected) >= g.cfg.MaxProtectedWords {
		return ErrProtectedLimit
	}
	g.protected[word] = true
	return nil
}

// RemoveProtected removes one protected term.
func (g *SearchSpellGovernor) RemoveProtected(word string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.protected[word] {
		return ErrProtectedNotFound
	}
	delete(g.protected, word)
	return nil
}

// ProtectedWords returns the protected terms in ascending order.
func (g *SearchSpellGovernor) ProtectedWords() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	words := make([]string, 0, len(g.protected))
	for word := range g.protected {
		words = append(words, word)
	}
	sort.Strings(words)
	return words
}

// IsProtected reports whether a term is protected.
func (g *SearchSpellGovernor) IsProtected(word string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.protected[word]
}

// SubmitQuery generates the ranked candidates for one term.
func (g *SearchSpellGovernor) SubmitQuery(term string) (QueryResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(term) == "" {
		return QueryResult{}, ErrInvalidTerm
	}

	// Protection and candidate generation are one atomic decision: a protected
	// term returns an empty table and never touches the dictionary matcher.
	if g.protected[term] {
		result := QueryResult{
			Term:       term,
			State:      QueryStateProtected,
			Protected:  true,
			Candidates: []Candidate{},
		}
		g.results[term] = result
		return cloneQueryResult(result), nil
	}

	candidates := g.buildCandidatesLocked(term)
	result := QueryResult{
		Term:       term,
		State:      QueryStateNoCandidate,
		Candidates: candidates,
	}
	if len(candidates) > 0 {
		top := candidates[0]
		if top.Level == LevelHigh {
			result.State = QueryStateCorrected
			result.Corrected = top.Term
			result.AutoReplaced = true
		} else {
			result.State = QueryStateSuggested
		}
	}
	g.results[term] = result
	return cloneQueryResult(result), nil
}

// Candidates returns the latest candidate list of one term.
func (g *SearchSpellGovernor) Candidates(term string) ([]Candidate, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(term) == "" {
		return nil, ErrInvalidTerm
	}
	if _, ok := g.results[term]; !ok {
		return nil, ErrNoCandidates
	}

	candidates := g.currentCandidatesLocked(term)
	if stored, ok := g.results[term]; ok {
		stored.Candidates = cloneCandidates(candidates)
		g.results[term] = stored
	}
	return cloneCandidates(candidates), nil
}

// ChooseCorrection adopts one candidate and records the feedback.
func (g *SearchSpellGovernor) ChooseCorrection(term, candidate string) (QueryResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	candidates, err := g.currentTableForActionLocked(term)
	if err != nil {
		return QueryResult{}, err
	}
	if !candidateInTable(candidates, candidate) {
		return QueryResult{}, ErrCandidateNotFound
	}

	g.feedback = append(g.feedback, feedbackEvent{
		term:      term,
		candidate: candidate,
		adopted:   true,
		at:        g.now,
	})

	result := QueryResult{
		Term:         term,
		State:        QueryStateCorrected,
		Candidates:   g.currentCandidatesLocked(term),
		Corrected:    candidate,
		AutoReplaced: false,
	}
	g.results[term] = result
	return cloneQueryResult(result), nil
}

// KeepOriginal rejects the top candidate and keeps the submitted term.
func (g *SearchSpellGovernor) KeepOriginal(term string) (QueryResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	candidates, err := g.currentTableForActionLocked(term)
	if err != nil {
		return QueryResult{}, err
	}
	top := candidates[0]

	g.feedback = append(g.feedback, feedbackEvent{
		term:      term,
		candidate: top.Term,
		adopted:   false,
		at:        g.now,
	})

	result := QueryResult{
		Term:         term,
		State:        QueryStateKept,
		Candidates:   g.currentCandidatesLocked(term),
		Corrected:    "",
		AutoReplaced: false,
	}
	g.results[term] = result
	return cloneQueryResult(result), nil
}

// RecordFeedback writes one adoption or rejection event for a candidate.
func (g *SearchSpellGovernor) RecordFeedback(term, candidate string, adopted bool) (FeedbackSummary, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	candidates, err := g.currentTableForActionLocked(term)
	if err != nil {
		return FeedbackSummary{}, err
	}
	if !candidateInTable(candidates, candidate) {
		return FeedbackSummary{}, ErrCandidateNotFound
	}

	g.feedback = append(g.feedback, feedbackEvent{
		term:      term,
		candidate: candidate,
		adopted:   adopted,
		at:        g.now,
	})

	summary, _ := g.feedbackSummaryLocked(term)
	if stored, ok := g.results[term]; ok {
		stored.Candidates = g.currentCandidatesLocked(term)
		g.results[term] = stored
	}
	return summary, nil
}

// FeedbackStats returns the in-window feedback summary of one term.
func (g *SearchSpellGovernor) FeedbackStats(term string) (FeedbackSummary, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.feedbackSummaryLocked(term)
}

// QueryState returns the latest query result of one term.
func (g *SearchSpellGovernor) QueryState(term string) (QueryResult, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	result, ok := g.results[term]
	if !ok {
		return QueryResult{}, false
	}
	return cloneQueryResult(result), true
}

func cloneCandidates(candidates []Candidate) []Candidate {
	cloned := make([]Candidate, len(candidates))
	copy(cloned, candidates)
	return cloned
}

func cloneQueryResult(result QueryResult) QueryResult {
	cloned := result
	cloned.Candidates = cloneCandidates(result.Candidates)
	return cloned
}

func candidateInTable(candidates []Candidate, candidate string) bool {
	for i := range candidates {
		if candidates[i].Term == candidate {
			return true
		}
	}
	return false
}

// currentTableForActionLocked returns the full current candidate table for a
// submitted term. Terms that were never submitted or that have no candidate
// table (including protected queries) fail with ErrNoCandidates.
func (g *SearchSpellGovernor) currentTableForActionLocked(term string) ([]Candidate, error) {
	if strings.TrimSpace(term) == "" {
		return nil, ErrInvalidTerm
	}
	if _, ok := g.results[term]; !ok {
		return nil, ErrNoCandidates
	}
	candidates := g.currentCandidatesLocked(term)
	if len(candidates) == 0 {
		return nil, ErrNoCandidates
	}
	return candidates, nil
}

// currentCandidatesLocked is the single candidate-table entry point. The
// protected-word check lives here so protection and generation can never be
// split across call paths. The caller must hold g.mu.
func (g *SearchSpellGovernor) currentCandidatesLocked(term string) []Candidate {
	if g.protected[term] {
		return []Candidate{}
	}
	return g.buildCandidatesLocked(term)
}

// feedbackCutoffLocked returns the oldest event timestamp still inside the
// configured feedback window. The caller must hold g.mu.
func (g *SearchSpellGovernor) feedbackCutoffLocked() time.Time {
	return g.now.Add(-g.cfg.FeedbackWindow)
}

// feedbackSummaryLocked aggregates only events inside the feedback window.
// The caller must hold g.mu.
func (g *SearchSpellGovernor) feedbackSummaryLocked(term string) (FeedbackSummary, bool) {
	summary := FeedbackSummary{Term: term}
	cutoff := g.feedbackCutoffLocked()
	found := false
	for _, event := range g.feedback {
		if event.term != term || event.at.Before(cutoff) {
			continue
		}
		found = true
		if event.adopted {
			summary.Adopted++
		} else {
			summary.Rejected++
		}
		if summary.LastFeedbackAt.IsZero() || event.at.After(summary.LastFeedbackAt) {
			summary.LastFeedbackAt = event.at
		}
	}
	return summary, found
}

type rankedDictionaryWord struct {
	term      string
	frequency int
	rank      int
}

// rankedDictionaryLocked returns dictionary words ordered by frequency
// descending and term ascending; the 1-based rank drives the high-frequency
// confidence cutoff. The caller must hold g.mu.
func (g *SearchSpellGovernor) rankedDictionaryLocked() []rankedDictionaryWord {
	words := make([]rankedDictionaryWord, 0, len(g.dictionary))
	for term, frequency := range g.dictionary {
		words = append(words, rankedDictionaryWord{term: term, frequency: frequency})
	}
	sort.Slice(words, func(i, j int) bool {
		if words[i].frequency != words[j].frequency {
			return words[i].frequency > words[j].frequency
		}
		return words[i].term < words[j].term
	})
	for i := range words {
		words[i].rank = i + 1
	}
	return words
}

func confidenceGrade(level string) int {
	switch level {
	case LevelMedium:
		return gradeMedium
	case LevelLow:
		return gradeLow
	default:
		return gradeHigh
	}
}

// buildCandidatesLocked generates the ranked candidate table for one term from
// the dictionary, applying in-window rejection demotion and the hard candidate
// cap. The caller must hold g.mu.
func (g *SearchSpellGovernor) buildCandidatesLocked(term string) []Candidate {
	words := g.rankedDictionaryLocked()
	cutoff := g.feedbackCutoffLocked()
	queryRunes := []rune(term)

	type rankedEntry struct {
		candidate    Candidate
		sortingGrade int
	}
	entries := make([]rankedEntry, 0)

	for _, word := range words {
		if word.term == term {
			continue
		}
		wordRunes := []rune(word.term)
		if absInt(len(queryRunes)-len(wordRunes)) > 2 {
			continue
		}
		distance := levenshteinDistance(queryRunes, wordRunes)
		if distance != 1 && distance != 2 {
			continue
		}

		level := LevelLow
		if distance == 2 {
			level = LevelMedium
		} else if word.rank <= g.cfg.HighFrequencyTop {
			level = LevelHigh
		}

		rejected := 0
		for _, event := range g.feedback {
			if event.term == term && event.candidate == word.term && !event.adopted && !event.at.Before(cutoff) {
				rejected++
			}
		}

		shift := 0
		if g.cfg.RejectThreshold > 0 {
			shift = rejected / g.cfg.RejectThreshold
		}
		sortingGrade := confidenceGrade(level) + shift
		if sortingGrade > gradeLow {
			sortingGrade = gradeLow
		}

		entries = append(entries, rankedEntry{
			candidate: Candidate{
				Term:         word.term,
				EditDistance: distance,
				Frequency:    word.frequency,
				Level:        level,
				Rejected:     rejected,
				RankShift:    shift,
			},
			sortingGrade: sortingGrade,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool {
		left := entries[i].candidate
		right := entries[j].candidate
		if entries[i].sortingGrade != entries[j].sortingGrade {
			return entries[i].sortingGrade < entries[j].sortingGrade
		}
		if left.EditDistance != right.EditDistance {
			return left.EditDistance < right.EditDistance
		}
		if left.Frequency != right.Frequency {
			return left.Frequency > right.Frequency
		}
		return left.Term < right.Term
	})

	if g.cfg.MaxCandidates > 0 && len(entries) > g.cfg.MaxCandidates {
		entries = entries[:g.cfg.MaxCandidates]
	}

	candidates := make([]Candidate, 0, len(entries))
	for index, entry := range entries {
		candidate := entry.candidate
		candidate.Rank = index + 1
		candidate.AutoReplace = index == 0 && candidate.Level == LevelHigh
		candidates = append(candidates, candidate)
	}
	return candidates
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// levenshteinDistance computes the Levenshtein edit distance between two
// rune slices.
func levenshteinDistance(source, target []rune) int {
	if len(source) == 0 {
		return len(target)
	}
	if len(target) == 0 {
		return len(source)
	}

	previous := make([]int, len(target)+1)
	current := make([]int, len(target)+1)
	for j := range previous {
		previous[j] = j
	}

	for i := 1; i <= len(source); i++ {
		current[0] = i
		for j := 1; j <= len(target); j++ {
			cost := 1
			if source[i-1] == target[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(target)]
}
