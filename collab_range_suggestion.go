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
	ErrInvalidDocument    = errors.New("invalid document")
	ErrDocumentExists     = errors.New("document already exists")
	ErrDocumentNotFound   = errors.New("document not found")
	ErrInvalidProposal    = errors.New("invalid range proposal")
	ErrQuoteMismatch      = errors.New("quoted text does not match the range")
	ErrSuggestionNotFound = errors.New("suggestion not found")
	ErrSuggestionClosed   = errors.New("suggestion already decided")
	ErrNotQueueHead       = errors.New("suggestion is not the queue head")
	ErrQuoteExpired       = errors.New("quoted text no longer present")
	ErrPendingLimit       = errors.New("pending suggestion limit reached")
	ErrBadSnapshot        = errors.New("malformed suggestion snapshot")
)

// Suggestion states.
const (
	SuggestionStatePending  = "pending"
	SuggestionStateAccepted = "accepted"
	SuggestionStateRejected = "rejected"
	SuggestionStateExpired  = "expired"
)

// SuggestionConfig carries the per-document pending limit.
type SuggestionConfig struct {
	MaxPendingPerDoc int
}

// DocumentVersion is one saved document revision.
type DocumentVersion struct {
	DocumentID string
	Version    int
	Content    string
}

// Proposal is the payload of one range suggestion.
type Proposal struct {
	Author      string
	Start       int
	End         int
	Quoted      string
	Replacement string
}

// Suggestion is one queued range suggestion.
type Suggestion struct {
	ID          string
	DocumentID  string
	Author      string
	Start       int
	End         int
	Quoted      string
	Replacement string
	Seq         int
	State       string
	Version     int
}

// RangeQueue is the pending queue of one range.
type RangeQueue struct {
	DocumentID string
	Start      int
	End        int
	Head       string
	PendingIDs []string
}

type rangeKey struct {
	start int
	end   int
}

type documentRecord struct {
	content string
	version int
}

type documentSnapshot struct {
	DocumentID string `json:"document_id"`
	Content    string `json:"content"`
	Version    int    `json:"version"`
}

type queueSnapshot struct {
	DocumentID string   `json:"document_id"`
	Start      int      `json:"start"`
	End        int      `json:"end"`
	IDs        []string `json:"ids"`
}

type suggestionSnapshot struct {
	Documents  []documentSnapshot `json:"documents"`
	Suggestion []Suggestion       `json:"suggestions"`
	Queues     []queueSnapshot    `json:"queues"`
	Seq        int                `json:"seq"`
	NextID     int                `json:"next_id"`
}

// CollabRangeSuggestion owns documents and their queued range suggestions.
type CollabRangeSuggestion struct {
	mu          sync.Mutex
	cfg         SuggestionConfig
	docs        map[string]*documentRecord
	suggestions map[string]*Suggestion
	queues      map[string]map[rangeKey][]string
	seq         int
	nextID      int
}

// NewCollabRangeSuggestion builds an empty suggestion service.
func NewCollabRangeSuggestion(cfg SuggestionConfig) *CollabRangeSuggestion {
	if cfg.MaxPendingPerDoc <= 0 {
		cfg.MaxPendingPerDoc = 64
	}
	return &CollabRangeSuggestion{
		cfg:         cfg,
		docs:        make(map[string]*documentRecord),
		suggestions: make(map[string]*Suggestion),
		queues:      make(map[string]map[rangeKey][]string),
	}
}

// Config returns the per-document pending limit.
func (c *CollabRangeSuggestion) Config() SuggestionConfig {
	return c.cfg
}

// CreateDocument registers a document at version one.
func (c *CollabRangeSuggestion) CreateDocument(documentID, content string) (DocumentVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !nonBlank(documentID) {
		return DocumentVersion{}, ErrInvalidDocument
	}
	if _, exists := c.docs[documentID]; exists {
		return DocumentVersion{}, ErrDocumentExists
	}

	c.docs[documentID] = &documentRecord{content: content, version: 1}
	c.queues[documentID] = make(map[rangeKey][]string)
	return DocumentVersion{DocumentID: documentID, Version: 1, Content: content}, nil
}

// Document returns the current revision of a document.
func (c *CollabRangeSuggestion) Document(documentID string) (DocumentVersion, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc, ok := c.docs[documentID]
	if !ok {
		return DocumentVersion{}, false
	}
	return DocumentVersion{DocumentID: documentID, Version: doc.version, Content: doc.content}, true
}

// Propose records a range suggestion and appends it to its range queue.
func (c *CollabRangeSuggestion) Propose(documentID string, proposal Proposal) (Suggestion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc, ok := c.docs[documentID]
	if !ok {
		return Suggestion{}, ErrDocumentNotFound
	}
	if !nonBlank(proposal.Author) {
		return Suggestion{}, ErrInvalidProposal
	}
	if !validProposalRange(proposal.Start, proposal.End, len(doc.content)) {
		return Suggestion{}, ErrInvalidProposal
	}
	if doc.content[proposal.Start:proposal.End] != proposal.Quoted {
		return Suggestion{}, ErrQuoteMismatch
	}
	if c.pendingCountLocked(documentID) >= c.cfg.MaxPendingPerDoc {
		return Suggestion{}, ErrPendingLimit
	}

	c.seq++
	c.nextID++
	suggestion := &Suggestion{
		ID:          fmt.Sprintf("suggestion-%d", c.nextID),
		DocumentID:  documentID,
		Author:      proposal.Author,
		Start:       proposal.Start,
		End:         proposal.End,
		Quoted:      proposal.Quoted,
		Replacement: proposal.Replacement,
		Seq:         c.seq,
		State:       SuggestionStatePending,
		Version:     0,
	}
	c.suggestions[suggestionKey(documentID, suggestion.ID)] = suggestion

	queueMap := c.queueMapLocked(documentID)
	key := rangeKey{start: proposal.Start, end: proposal.End}
	queueMap[key] = append(queueMap[key], suggestion.ID)

	return cloneSuggestion(suggestion), nil
}

// Accept applies the head suggestion of a range and creates a new revision.
func (c *CollabRangeSuggestion) Accept(documentID, suggestionID string) (DocumentVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc, ok := c.docs[documentID]
	if !ok {
		return DocumentVersion{}, ErrDocumentNotFound
	}
	suggestion, ok := c.suggestions[suggestionKey(documentID, suggestionID)]
	if !ok {
		return DocumentVersion{}, ErrSuggestionNotFound
	}
	if suggestion.State != SuggestionStatePending {
		return DocumentVersion{}, ErrSuggestionClosed
	}

	key := rangeKey{start: suggestion.Start, end: suggestion.End}
	queue := c.queues[documentID][key]
	if len(queue) == 0 || queue[0] != suggestion.ID {
		return DocumentVersion{}, ErrNotQueueHead
	}

	if !quoteMatchesRange(doc.content, suggestion) {
		suggestion.State = SuggestionStateExpired
		c.removeFromQueueLocked(documentID, key, suggestion.ID)
		return DocumentVersion{}, ErrQuoteExpired
	}

	doc.content = doc.content[:suggestion.Start] + suggestion.Replacement + doc.content[suggestion.End:]
	doc.version++
	suggestion.State = SuggestionStateAccepted
	suggestion.Version = doc.version
	c.removeFromQueueLocked(documentID, key, suggestion.ID)

	return DocumentVersion{DocumentID: documentID, Version: doc.version, Content: doc.content}, nil
}

// Reject closes a pending suggestion without touching the document.
func (c *CollabRangeSuggestion) Reject(documentID, suggestionID string) (Suggestion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.docs[documentID]; !ok {
		return Suggestion{}, ErrDocumentNotFound
	}
	suggestion, ok := c.suggestions[suggestionKey(documentID, suggestionID)]
	if !ok {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if suggestion.State != SuggestionStatePending {
		return Suggestion{}, ErrSuggestionClosed
	}

	suggestion.State = SuggestionStateRejected
	c.removeFromQueueLocked(documentID, rangeKey{start: suggestion.Start, end: suggestion.End}, suggestion.ID)
	return cloneSuggestion(suggestion), nil
}

// Expire closes a pending suggestion as no longer applicable.
func (c *CollabRangeSuggestion) Expire(documentID, suggestionID string) (Suggestion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.docs[documentID]; !ok {
		return Suggestion{}, ErrDocumentNotFound
	}
	suggestion, ok := c.suggestions[suggestionKey(documentID, suggestionID)]
	if !ok {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if suggestion.State != SuggestionStatePending {
		return Suggestion{}, ErrSuggestionClosed
	}

	suggestion.State = SuggestionStateExpired
	c.removeFromQueueLocked(documentID, rangeKey{start: suggestion.Start, end: suggestion.End}, suggestion.ID)
	return cloneSuggestion(suggestion), nil
}

// GetProposal returns one suggestion.
func (c *CollabRangeSuggestion) GetProposal(documentID, suggestionID string) (Suggestion, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	suggestion, ok := c.suggestions[suggestionKey(documentID, suggestionID)]
	if !ok {
		return Suggestion{}, false
	}
	return cloneSuggestion(suggestion), true
}

// ListQueue returns the pending queue of one range in submission order.
func (c *CollabRangeSuggestion) ListQueue(documentID string, start, end int) (RangeQueue, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.docs[documentID]; !ok {
		return RangeQueue{}, ErrDocumentNotFound
	}

	key := rangeKey{start: start, end: end}
	pendingIDs := cloneStrings(c.queues[documentID][key])
	if pendingIDs == nil {
		pendingIDs = []string{}
	}
	head := ""
	if len(pendingIDs) > 0 {
		head = pendingIDs[0]
	}
	return RangeQueue{
		DocumentID: documentID,
		Start:      start,
		End:        end,
		Head:       head,
		PendingIDs: pendingIDs,
	}, nil
}

// PendingCount returns the number of pending suggestions of a document.
func (c *CollabRangeSuggestion) PendingCount(documentID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pendingCountLocked(documentID)
}

// Snapshot serialises documents, suggestions and queues.
func (c *CollabRangeSuggestion) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := suggestionSnapshot{
		Documents:  make([]documentSnapshot, 0, len(c.docs)),
		Suggestion: make([]Suggestion, 0, len(c.suggestions)),
		Queues:     make([]queueSnapshot, 0),
		Seq:        c.seq,
		NextID:     c.nextID,
	}

	for documentID, document := range c.docs {
		snapshot.Documents = append(snapshot.Documents, documentSnapshot{
			DocumentID: documentID,
			Content:    document.content,
			Version:    document.version,
		})
	}
	sort.Slice(snapshot.Documents, func(i, j int) bool {
		return snapshot.Documents[i].DocumentID < snapshot.Documents[j].DocumentID
	})

	for _, suggestion := range c.suggestions {
		snapshot.Suggestion = append(snapshot.Suggestion, cloneSuggestion(suggestion))
	}
	sort.Slice(snapshot.Suggestion, func(i, j int) bool {
		left := snapshot.Suggestion[i]
		right := snapshot.Suggestion[j]
		if left.DocumentID != right.DocumentID {
			return left.DocumentID < right.DocumentID
		}
		return left.Seq < right.Seq
	})

	for documentID, queues := range c.queues {
		for key, ids := range queues {
			if len(ids) == 0 {
				continue
			}
			snapshot.Queues = append(snapshot.Queues, queueSnapshot{
				DocumentID: documentID,
				Start:      key.start,
				End:        key.end,
				IDs:        cloneStrings(ids),
			})
		}
	}
	sortedQueues(snapshot.Queues)

	return encodeSuggestionSnapshot(snapshot)
}

// Restore replaces the suggestion service content with a snapshot payload.
func (c *CollabRangeSuggestion) Restore(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return ErrBadSnapshot
	}

	var snapshot suggestionSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	docs, suggestions, queues, err := buildRestoredState(&snapshot)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.docs = docs
	c.suggestions = suggestions
	c.queues = queues
	c.seq = snapshot.Seq
	c.nextID = snapshot.NextID
	c.mu.Unlock()
	return nil
}

func (c *CollabRangeSuggestion) queueMapLocked(documentID string) map[rangeKey][]string {
	queues, ok := c.queues[documentID]
	if !ok {
		queues = make(map[rangeKey][]string)
		c.queues[documentID] = queues
	}
	return queues
}

func (c *CollabRangeSuggestion) pendingCountLocked(documentID string) int {
	count := 0
	for _, suggestion := range c.suggestions {
		if suggestion.DocumentID == documentID && suggestion.State == SuggestionStatePending {
			count++
		}
	}
	return count
}

func (c *CollabRangeSuggestion) removeFromQueueLocked(documentID string, key rangeKey, suggestionID string) {
	queues := c.queues[documentID]
	queue := queues[key]
	for index, queuedID := range queue {
		if queuedID != suggestionID {
			continue
		}
		queue = append(queue[:index], queue[index+1:]...)
		break
	}
	if len(queue) == 0 {
		delete(queues, key)
		return
	}
	queues[key] = queue
}

func quoteMatchesRange(content string, suggestion *Suggestion) bool {
	if suggestion.Start < 0 || suggestion.End < suggestion.Start || suggestion.End > len(content) {
		return false
	}
	return content[suggestion.Start:suggestion.End] == suggestion.Quoted
}

func buildRestoredState(snapshot *suggestionSnapshot) (
	map[string]*documentRecord,
	map[string]*Suggestion,
	map[string]map[rangeKey][]string,
	error,
) {
	docs := make(map[string]*documentRecord, len(snapshot.Documents))
	for _, document := range snapshot.Documents {
		if !nonBlank(document.DocumentID) || document.Version < 1 {
			return nil, nil, nil, fmt.Errorf("%w: invalid document record", ErrBadSnapshot)
		}
		if _, exists := docs[document.DocumentID]; exists {
			return nil, nil, nil, fmt.Errorf("%w: duplicate document record", ErrBadSnapshot)
		}
		docs[document.DocumentID] = &documentRecord{content: document.Content, version: document.Version}
	}

	suggestions := make(map[string]*Suggestion, len(snapshot.Suggestion))
	for index := range snapshot.Suggestion {
		record := snapshot.Suggestion[index]
		if !nonBlank(record.ID) || !nonBlank(record.DocumentID) {
			return nil, nil, nil, fmt.Errorf("%w: invalid suggestion record", ErrBadSnapshot)
		}
		if _, exists := docs[record.DocumentID]; !exists {
			return nil, nil, nil, fmt.Errorf("%w: suggestion references missing document", ErrBadSnapshot)
		}
		if record.Start < 0 || record.End < record.Start {
			return nil, nil, nil, fmt.Errorf("%w: invalid suggestion range", ErrBadSnapshot)
		}
		switch record.State {
		case SuggestionStatePending, SuggestionStateAccepted, SuggestionStateRejected, SuggestionStateExpired:
		default:
			return nil, nil, nil, fmt.Errorf("%w: invalid suggestion state", ErrBadSnapshot)
		}
		recordKey := suggestionKey(record.DocumentID, record.ID)
		if _, exists := suggestions[recordKey]; exists {
			return nil, nil, nil, fmt.Errorf("%w: duplicate suggestion record", ErrBadSnapshot)
		}
		copyRecord := record
		suggestions[recordKey] = &copyRecord
	}

	queues := make(map[string]map[rangeKey][]string)
	queuedCount := make(map[string]int)
	for _, queue := range snapshot.Queues {
		if _, exists := docs[queue.DocumentID]; !exists {
			return nil, nil, nil, fmt.Errorf("%w: queue references missing document", ErrBadSnapshot)
		}
		key := rangeKey{start: queue.Start, end: queue.End}
		queueMap, exists := queues[queue.DocumentID]
		if !exists {
			queueMap = make(map[rangeKey][]string)
			queues[queue.DocumentID] = queueMap
		}
		if _, exists := queueMap[key]; exists {
			return nil, nil, nil, fmt.Errorf("%w: duplicate range queue", ErrBadSnapshot)
		}

		ids := make([]string, 0, len(queue.IDs))
		seen := make(map[string]struct{}, len(queue.IDs))
		for _, id := range queue.IDs {
			suggestion, exists := suggestions[suggestionKey(queue.DocumentID, id)]
			if !exists {
				return nil, nil, nil, fmt.Errorf("%w: queue references missing suggestion", ErrBadSnapshot)
			}
			if suggestion.State != SuggestionStatePending {
				return nil, nil, nil, fmt.Errorf("%w: queue contains decided suggestion", ErrBadSnapshot)
			}
			if suggestion.Start != queue.Start || suggestion.End != queue.End {
				return nil, nil, nil, fmt.Errorf("%w: queue range does not match suggestion", ErrBadSnapshot)
			}
			if _, duplicate := seen[id]; duplicate {
				return nil, nil, nil, fmt.Errorf("%w: duplicate queue entry", ErrBadSnapshot)
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
			queuedCount[suggestionKey(queue.DocumentID, id)]++
		}
		queueMap[key] = ids
	}

	for recordKey, suggestion := range suggestions {
		if suggestion.State == SuggestionStatePending {
			if queuedCount[recordKey] != 1 {
				return nil, nil, nil, fmt.Errorf("%w: pending suggestion missing from queue", ErrBadSnapshot)
			}
		} else if queuedCount[recordKey] != 0 {
			return nil, nil, nil, fmt.Errorf("%w: decided suggestion remains in queue", ErrBadSnapshot)
		}
	}

	return docs, suggestions, queues, nil
}

func suggestionKey(documentID, suggestionID string) string {
	return documentID + "/" + suggestionID
}

func cloneSuggestion(s *Suggestion) Suggestion {
	return *s
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func sortedQueues(queues []queueSnapshot) {
	sort.Slice(queues, func(i, j int) bool {
		if queues[i].DocumentID != queues[j].DocumentID {
			return queues[i].DocumentID < queues[j].DocumentID
		}
		if queues[i].Start != queues[j].Start {
			return queues[i].Start < queues[j].Start
		}
		return queues[i].End < queues[j].End
	})
}

func validProposalRange(start, end, length int) bool {
	if start < 0 || end < start || end > length {
		return false
	}
	return true
}

func nonBlank(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func encodeSuggestionSnapshot(snapshot suggestionSnapshot) ([]byte, error) {
	return json.Marshal(snapshot)
}
