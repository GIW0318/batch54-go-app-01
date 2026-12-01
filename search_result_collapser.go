package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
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

const (
	snapshotFormat  = "gsb/batch54-go-app-search-07/collapser"
	snapshotVersion = 1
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

type groupState struct {
	key           string
	collapsed     bool
	reselectCount int
	registeredSeq int
	changeNote    string
	members       map[string]struct{}
}

type snapshotDocument struct {
	Key      string  `json:"key"`
	GroupKey string  `json:"group_key"`
	Score    float64 `json:"score"`
	Title    string  `json:"title"`
}

type snapshotGroup struct {
	Key           string             `json:"key"`
	Collapsed     bool               `json:"collapsed"`
	ReselectCount int                `json:"reselect_count"`
	RegisteredSeq int                `json:"registered_seq"`
	Documents     []snapshotDocument `json:"documents"`
}

type snapshotFile struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Groups  []snapshotGroup `json:"groups"`
}

// SearchResultCollapser folds ranked results into groups with one representative.
type SearchResultCollapser struct {
	mu            sync.Mutex
	cfg           CollapseConfig
	now           time.Time
	groupSeq      int
	groups        map[string]*groupState
	documents     map[string]SearchDocument
	documentGroup map[string]string
}

// NewSearchResultCollapser builds an empty collapser with the given ceilings.
func NewSearchResultCollapser(cfg CollapseConfig) *SearchResultCollapser {
	return &SearchResultCollapser{
		cfg:           cfg,
		groups:        make(map[string]*groupState),
		documents:     make(map[string]SearchDocument),
		documentGroup: make(map[string]string),
	}
}

// Config returns the ceilings the collapser was built with.
func (c *SearchResultCollapser) Config() CollapseConfig {
	return c.cfg
}

// SetNow moves the collapser clock used by explanations.
func (c *SearchResultCollapser) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func (c *SearchResultCollapser) currentTimeLocked() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validScore(score float64) bool {
	return !math.IsNaN(score) && !math.IsInf(score, 0)
}

func validateDocument(doc SearchDocument) (string, string, error) {
	if isBlank(doc.Key) {
		return "", "", ErrInvalidDocument
	}
	if isBlank(doc.GroupKey) {
		return "", "", ErrInvalidGroupKey
	}
	if !validScore(doc.Score) {
		return "", "", ErrInvalidDocument
	}
	return doc.Key, doc.GroupKey, nil
}

func limitReached(current, limit int) bool {
	return limit >= 0 && current >= limit
}

// rankedDocuments returns a defensive copy ordered by score descending and
// document key ascending for equal scores.
func rankedDocuments(documents []SearchDocument) []SearchDocument {
	ordered := make([]SearchDocument, len(documents))
	copy(ordered, documents)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Score != ordered[j].Score {
			return ordered[i].Score > ordered[j].Score
		}
		return ordered[i].Key < ordered[j].Key
	})
	return ordered
}

func (c *SearchResultCollapser) documentsForGroupLocked(group *groupState) []SearchDocument {
	documents := make([]SearchDocument, 0, len(group.members))
	for docKey := range group.members {
		if doc, ok := c.documents[docKey]; ok {
			documents = append(documents, doc)
		}
	}
	return rankedDocuments(documents)
}

func (c *SearchResultCollapser) representativeLocked(group *groupState) (SearchDocument, bool) {
	documents := c.documentsForGroupLocked(group)
	if len(documents) == 0 {
		return SearchDocument{}, false
	}
	return documents[0], true
}

func representativeKeyLocked(c *SearchResultCollapser, group *groupState) string {
	if representative, ok := c.representativeLocked(group); ok {
		return representative.Key
	}
	return ""
}

func (c *SearchResultCollapser) viewForGroupLocked(group *groupState) CollapsedGroup {
	return CollapsedGroup{
		GroupKey:       group.key,
		Count:          len(group.members),
		Collapsed:      group.collapsed,
		Representative: representativeKeyLocked(c, group),
	}
}

func (c *SearchResultCollapser) sortedGroupKeysLocked() []string {
	keys := make([]string, 0, len(c.groups))
	for groupKey := range c.groups {
		keys = append(keys, groupKey)
	}
	sort.Strings(keys)
	return keys
}

func (c *SearchResultCollapser) groupsByRegistrationLocked() []*groupState {
	groups := make([]*groupState, 0, len(c.groups))
	for _, group := range c.groups {
		groups = append(groups, group)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].registeredSeq != groups[j].registeredSeq {
			return groups[i].registeredSeq < groups[j].registeredSeq
		}
		return groups[i].key < groups[j].key
	})
	return groups
}

func (c *SearchResultCollapser) createGroupLocked(groupKey string) *groupState {
	c.groupSeq++
	group := &groupState{
		key:           groupKey,
		registeredSeq: c.groupSeq,
		members:       make(map[string]struct{}),
	}
	c.groups[groupKey] = group
	return group
}

// SubmitResult adds one ranked result to the pre-collapse set.
func (c *SearchResultCollapser) SubmitResult(doc SearchDocument) error {
	docKey, groupKey, err := validateDocument(doc)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.documents[docKey]; exists {
		return ErrDuplicateResult
	}

	group, exists := c.groups[groupKey]
	if !exists {
		if limitReached(len(c.groups), c.cfg.MaxGroups) {
			return ErrGroupLimit
		}
		if limitReached(0, c.cfg.MaxResultsPerGroup) {
			return ErrGroupFull
		}
		group = c.createGroupLocked(groupKey)
	} else if limitReached(len(group.members), c.cfg.MaxResultsPerGroup) {
		return ErrGroupFull
	}

	previousRepresentative := representativeKeyLocked(c, group)

	doc.Key = docKey
	doc.GroupKey = groupKey
	c.documents[docKey] = doc
	c.documentGroup[docKey] = groupKey
	group.members[docKey] = struct{}{}

	currentRepresentative := representativeKeyLocked(c, group)
	if previousRepresentative != "" && currentRepresentative != previousRepresentative {
		group.changeNote = fmt.Sprintf(
			"submission changed representative from %s to %s by score descending and key ascending",
			previousRepresentative, currentRepresentative,
		)
	}
	return nil
}

// SetGroupKey moves one result to another group.
func (c *SearchResultCollapser) SetGroupKey(docKey, groupKey string) error {
	if isBlank(groupKey) {
		return ErrInvalidGroupKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	doc, exists := c.documents[docKey]
	if !exists {
		return ErrResultNotFound
	}

	sourceKey := c.documentGroup[docKey]
	source := c.groups[sourceKey]
	if source == nil {
		return ErrResultNotFound
	}

	if groupKey == sourceKey {
		doc.GroupKey = groupKey
		c.documents[docKey] = doc
		return nil
	}

	target, targetExists := c.groups[groupKey]
	if !targetExists {
		if limitReached(len(c.groups), c.cfg.MaxGroups) {
			return ErrGroupLimit
		}
		if limitReached(0, c.cfg.MaxResultsPerGroup) {
			return ErrGroupFull
		}
		target = c.createGroupLocked(groupKey)
	} else if limitReached(len(target.members), c.cfg.MaxResultsPerGroup) {
		return ErrGroupFull
	}

	sourcePreviousRepresentative := representativeKeyLocked(c, source)
	targetPreviousRepresentative := representativeKeyLocked(c, target)

	delete(source.members, docKey)
	delete(c.documentGroup, docKey)

	doc.GroupKey = groupKey
	c.documents[docKey] = doc
	c.documentGroup[docKey] = groupKey
	target.members[docKey] = struct{}{}

	sourceCurrentRepresentative := representativeKeyLocked(c, source)
	if sourceCurrentRepresentative != sourcePreviousRepresentative {
		if sourceCurrentRepresentative == "" {
			source.changeNote = fmt.Sprintf(
				"result %s moved to group %s; previous representative %s left and the source group is now empty",
				docKey, groupKey, sourcePreviousRepresentative,
			)
		} else {
			source.changeNote = fmt.Sprintf(
				"result %s moved to group %s; source representative changed from %s to %s",
				docKey, groupKey, sourcePreviousRepresentative, sourceCurrentRepresentative,
			)
		}
	}

	targetCurrentRepresentative := representativeKeyLocked(c, target)
	if targetCurrentRepresentative != targetPreviousRepresentative {
		if targetPreviousRepresentative == "" {
			target.changeNote = fmt.Sprintf(
				"result %s moved into group %s and became its representative %s",
				docKey, groupKey, targetCurrentRepresentative,
			)
		} else {
			target.changeNote = fmt.Sprintf(
				"result %s moved into group %s; target representative changed from %s to %s",
				docKey, groupKey, targetPreviousRepresentative, targetCurrentRepresentative,
			)
		}
	}

	return nil
}

// UpdateScore changes the ranking score of one result.
func (c *SearchResultCollapser) UpdateScore(docKey string, score float64) error {
	if !validScore(score) {
		return ErrInvalidDocument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	doc, exists := c.documents[docKey]
	if !exists {
		return ErrResultNotFound
	}

	group := c.groups[c.documentGroup[docKey]]
	if group == nil {
		return ErrResultNotFound
	}
	previousRepresentative := representativeKeyLocked(c, group)

	doc.Score = score
	c.documents[docKey] = doc

	currentRepresentative := representativeKeyLocked(c, group)
	if currentRepresentative != previousRepresentative {
		group.changeNote = fmt.Sprintf(
			"score update changed representative from %s to %s using the current ranking rule",
			previousRepresentative, currentRepresentative,
		)
	}
	return nil
}

// Collapse folds one group to its representative without changing the count.
func (c *SearchResultCollapser) Collapse(groupKey string) (CollapsedGroup, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return CollapsedGroup{}, ErrGroupNotFound
	}

	group.collapsed = true
	return c.viewForGroupLocked(group), nil
}

// CollapseAll folds every group.
func (c *SearchResultCollapser) CollapseAll() ([]CollapsedGroup, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := c.sortedGroupKeysLocked()
	result := make([]CollapsedGroup, 0, len(keys))
	for _, groupKey := range keys {
		group := c.groups[groupKey]
		group.collapsed = true
		result = append(result, c.viewForGroupLocked(group))
	}
	return result, nil
}

// GroupCount returns the pre-collapse result count of one group.
func (c *SearchResultCollapser) GroupCount(groupKey string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return 0, ErrGroupNotFound
	}
	return len(group.members), nil
}

// Representative returns the current representative of one group.
func (c *SearchResultCollapser) Representative(groupKey string) (SearchDocument, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return SearchDocument{}, ErrGroupNotFound
	}
	representative, ok := c.representativeLocked(group)
	if !ok {
		return SearchDocument{}, ErrResultNotFound
	}
	return representative, nil
}

// Reselect recomputes the representative of one group.
func (c *SearchResultCollapser) Reselect(groupKey string) (CollapsedGroup, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return CollapsedGroup{}, ErrGroupNotFound
	}
	if limitReached(group.reselectCount, c.cfg.MaxReselectsPerGroup) {
		return CollapsedGroup{}, ErrReselectLimit
	}

	group.reselectCount++
	view := c.viewForGroupLocked(group)
	group.changeNote = fmt.Sprintf(
		"manual reselect #%d used the current group set and selected %s",
		group.reselectCount, view.Representative,
	)
	return view, nil
}

// Expand returns every result of one group in ranked order.
func (c *SearchResultCollapser) Expand(groupKey string) ([]SearchDocument, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return nil, ErrGroupNotFound
	}

	group.collapsed = false
	return c.documentsForGroupLocked(group), nil
}

// Explain reports the count, representative and reason of one group.
func (c *SearchResultCollapser) Explain(groupKey string) (CollapseExplanation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return CollapseExplanation{}, ErrGroupNotFound
	}

	ordered := c.documentsForGroupLocked(group)
	representative := ""
	reason := c.buildReasonLocked(group, ordered)
	if len(ordered) > 0 {
		representative = ordered[0].Key
	}

	return CollapseExplanation{
		GroupKey:       group.key,
		Count:          len(group.members),
		Representative: representative,
		Collapsed:      group.collapsed,
		Reason:         reason,
		ComparedAt:     c.currentTimeLocked(),
	}, nil
}

func (c *SearchResultCollapser) buildReasonLocked(group *groupState, ordered []SearchDocument) string {
	if len(ordered) == 0 {
		reason := fmt.Sprintf(
			"group %q is empty: its pre-collapse count is 0 and the group identity is retained; no representative exists",
			group.key,
		)
		if group.changeNote != "" {
			reason += "; latest change: " + group.changeNote
		}
		return reason
	}

	topScore := ordered[0].Score
	tiedKeys := make([]string, 0)
	for _, doc := range ordered {
		if doc.Score != topScore {
			break
		}
		tiedKeys = append(tiedKeys, doc.Key)
	}

	var reason string
	if len(tiedKeys) > 1 {
		reason = fmt.Sprintf(
			"group %q has %d pre-collapse result(s); documents %s tie at the highest score %g; the tie is broken by document key ascending and representative %s is selected",
			group.key, len(group.members), strings.Join(tiedKeys, ", "), topScore, ordered[0].Key,
		)
	} else {
		reason = fmt.Sprintf(
			"group %q has %d pre-collapse result(s); representative %s has the highest score %g under score descending and document key ascending",
			group.key, len(group.members), ordered[0].Key, topScore,
		)
	}

	if group.changeNote != "" {
		reason += "; latest change: " + group.changeNote
	}
	return reason
}

// DeleteResult removes one result from the pre-collapse set.
func (c *SearchResultCollapser) DeleteResult(docKey string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	_, exists := c.documents[docKey]
	if !exists {
		return ErrResultNotFound
	}

	groupKey := c.documentGroup[docKey]
	group := c.groups[groupKey]
	if group == nil {
		delete(c.documents, docKey)
		delete(c.documentGroup, docKey)
		return ErrResultNotFound
	}

	previousRepresentative := representativeKeyLocked(c, group)
	delete(group.members, docKey)
	delete(c.documents, docKey)
	delete(c.documentGroup, docKey)

	currentRepresentative := representativeKeyLocked(c, group)
	if previousRepresentative == docKey && currentRepresentative != docKey {
		if currentRepresentative == "" {
			group.changeNote = fmt.Sprintf(
				"representative %s was deleted; the group is now empty, its count is 0, and its group identity is retained",
				docKey,
			)
		} else {
			group.changeNote = fmt.Sprintf(
				"representative %s was deleted; %s was reselected from the remaining pre-collapse results",
				docKey, currentRepresentative,
			)
		}
	} else if currentRepresentative != previousRepresentative {
		group.changeNote = fmt.Sprintf(
			"deletion changed representative from %s to %s",
			previousRepresentative, currentRepresentative,
		)
	}
	return nil
}

// Groups returns every group in group key order.
func (c *SearchResultCollapser) Groups() []CollapsedGroup {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := c.sortedGroupKeysLocked()
	groups := make([]CollapsedGroup, 0, len(keys))
	for _, groupKey := range keys {
		groups = append(groups, c.viewForGroupLocked(c.groups[groupKey]))
	}
	return groups
}

// Results returns the pre-collapse results of one group in ranked order.
func (c *SearchResultCollapser) Results(groupKey string) []SearchDocument {
	c.mu.Lock()
	defer c.mu.Unlock()

	group, exists := c.groups[groupKey]
	if !exists {
		return nil
	}
	return c.documentsForGroupLocked(group)
}

// Snapshot serialises groups, result membership and reselect counters.
func (c *SearchResultCollapser) Snapshot() ([]byte, error) {
	c.mu.Lock()
	payload := c.buildSnapshotLocked()
	c.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal collapser snapshot: %w", err)
	}
	return data, nil
}

func (c *SearchResultCollapser) buildSnapshotLocked() snapshotFile {
	payload := snapshotFile{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Groups:  make([]snapshotGroup, 0, len(c.groups)),
	}

	for _, group := range c.groupsByRegistrationLocked() {
		documents := c.documentsForGroupLocked(group)
		snapshotDocuments := make([]snapshotDocument, 0, len(documents))
		for _, doc := range documents {
			snapshotDocuments = append(snapshotDocuments, snapshotDocument{
				Key:      doc.Key,
				GroupKey: group.key,
				Score:    doc.Score,
				Title:    doc.Title,
			})
		}
		payload.Groups = append(payload.Groups, snapshotGroup{
			Key:           group.key,
			Collapsed:     group.collapsed,
			ReselectCount: group.reselectCount,
			RegisteredSeq: group.registeredSeq,
			Documents:     snapshotDocuments,
		})
	}
	return payload
}

// Restore replaces the collapser content with a snapshot payload. A malformed
// or semantically invalid payload leaves the current collapser untouched.
func (c *SearchResultCollapser) Restore(data []byte) error {
	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion || payload.Groups == nil {
		return ErrBadSnapshot
	}

	nextGroups := make(map[string]*groupState, len(payload.Groups))
	nextDocuments := make(map[string]SearchDocument)
	nextDocumentGroup := make(map[string]string)
	nextGroupSeq := 0

	for _, snapshotGroupData := range payload.Groups {
		groupKey := snapshotGroupData.Key
		if isBlank(groupKey) {
			return ErrBadSnapshot
		}
		if _, duplicate := nextGroups[groupKey]; duplicate {
			return ErrBadSnapshot
		}
		if snapshotGroupData.ReselectCount < 0 || snapshotGroupData.RegisteredSeq < 0 {
			return ErrBadSnapshot
		}
		if snapshotGroupData.RegisteredSeq > nextGroupSeq {
			nextGroupSeq = snapshotGroupData.RegisteredSeq
		}

		group := &groupState{
			key:           groupKey,
			collapsed:     snapshotGroupData.Collapsed,
			reselectCount: snapshotGroupData.ReselectCount,
			registeredSeq: snapshotGroupData.RegisteredSeq,
			members:       make(map[string]struct{}, len(snapshotGroupData.Documents)),
		}
		nextGroups[groupKey] = group

		seenInGroup := make(map[string]struct{}, len(snapshotGroupData.Documents))
		for _, snapshotDocumentData := range snapshotGroupData.Documents {
			docKey := snapshotDocumentData.Key
			if isBlank(docKey) || !validScore(snapshotDocumentData.Score) {
				return ErrBadSnapshot
			}
			if _, duplicate := nextDocuments[docKey]; duplicate {
				return ErrBadSnapshot
			}
			if _, duplicate := seenInGroup[docKey]; duplicate {
				return ErrBadSnapshot
			}

			seenInGroup[docKey] = struct{}{}
			nextDocuments[docKey] = SearchDocument{
				Key:      docKey,
				GroupKey: groupKey,
				Score:    snapshotDocumentData.Score,
				Title:    snapshotDocumentData.Title,
			}
			nextDocumentGroup[docKey] = groupKey
			group.members[docKey] = struct{}{}
		}
	}

	c.mu.Lock()
	c.groups = nextGroups
	c.documents = nextDocuments
	c.documentGroup = nextDocumentGroup
	c.groupSeq = nextGroupSeq
	c.mu.Unlock()
	return nil
}
