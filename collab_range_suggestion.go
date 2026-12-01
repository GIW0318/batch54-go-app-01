package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	return DocumentVersion{}, errNotImplemented
}

// Document returns the current revision of a document.
func (c *CollabRangeSuggestion) Document(documentID string) (DocumentVersion, bool) {
	return DocumentVersion{}, false
}

// Propose records a range suggestion and appends it to its range queue.
func (c *CollabRangeSuggestion) Propose(documentID string, proposal Proposal) (Suggestion, error) {
	return Suggestion{}, errNotImplemented
}

// Accept applies the head suggestion of a range and creates a new revision.
func (c *CollabRangeSuggestion) Accept(documentID, suggestionID string) (DocumentVersion, error) {
	return DocumentVersion{}, errNotImplemented
}

// Reject closes a pending suggestion without touching the document.
func (c *CollabRangeSuggestion) Reject(documentID, suggestionID string) (Suggestion, error) {
	return Suggestion{}, errNotImplemented
}

// Expire closes a pending suggestion as no longer applicable.
func (c *CollabRangeSuggestion) Expire(documentID, suggestionID string) (Suggestion, error) {
	return Suggestion{}, errNotImplemented
}

// GetProposal returns one suggestion.
func (c *CollabRangeSuggestion) GetProposal(documentID, suggestionID string) (Suggestion, bool) {
	return Suggestion{}, false
}

// ListQueue returns the pending queue of one range in submission order.
func (c *CollabRangeSuggestion) ListQueue(documentID string, start, end int) (RangeQueue, error) {
	return RangeQueue{}, errNotImplemented
}

// PendingCount returns the number of pending suggestions of a document.
func (c *CollabRangeSuggestion) PendingCount(documentID string) int {
	return 0
}

// Snapshot serialises documents, suggestions and queues.
func (c *CollabRangeSuggestion) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the suggestion service content with a snapshot payload.
func (c *CollabRangeSuggestion) Restore(data []byte) error {
	return errNotImplemented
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

func encodeSuggestionSnapshot(s suggestionSnapshot) ([]byte, error) {
	return json.Marshal(s)
}
