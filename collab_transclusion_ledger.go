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
	ErrInvalidBlock      = errors.New("invalid content block")
	ErrBlockExists       = errors.New("content block already registered")
	ErrBlockNotFound     = errors.New("content block not found")
	ErrBlockLimit        = errors.New("content block limit reached")
	ErrInvalidReference  = errors.New("invalid reference")
	ErrReferenceLimit    = errors.New("reference limit reached")
	ErrReferenceNotFound = errors.New("reference not found")
	ErrPositionOccupied  = errors.New("target position already holds another reference")
	ErrCycle             = errors.New("reference would create a cycle")
	ErrReferencePending  = errors.New("reference has no bound source")
	ErrReferenceDetached = errors.New("reference is detached")
	ErrStateConflict     = errors.New("reference state conflict")
	ErrSourceUnavailable = errors.New("source block is unavailable")
	ErrBadSnapshot       = errors.New("malformed transclusion snapshot")
)

// Reference states.
const (
	ReferenceStatePending  = "pending"
	ReferenceStateLive     = "live"
	ReferenceStateSnapshot = "snapshot"
	ReferenceStateDetached = "detached"
)

// Reference modes returned by Resolve.
const (
	ModeLive     = "live"
	ModeSnapshot = "snapshot"
)

const snapshotVersion = 1

// LedgerConfig carries the hard limits of the ledger.
type LedgerConfig struct {
	MaxBlocks     int
	MaxReferences int
}

// Block is one addressable content block.
type Block struct {
	DocID      string
	BlockID    string
	Namespace  string
	Content    string
	Generation int
	Available  bool
}

// ReferenceRequest asks for a transclusion at a target position.
type ReferenceRequest struct {
	SourceDocID    string
	SourceBlockID  string
	TargetDocID    string
	TargetBlockID  string
	TargetPosition string
}

// ContentReference is one transclusion edge of the reference graph.
type ContentReference struct {
	ReferenceID    string
	SourceDocID    string
	SourceBlockID  string
	TargetDocID    string
	TargetBlockID  string
	TargetPosition string
	State          string
	Generation     int
	Content        string
	DetachReason   string
}

// ResolvedContent is what a reader sees for one reference.
type ResolvedContent struct {
	ReferenceID string
	Content     string
	Generation  int
	Mode        string
	ReadOnly    bool
}

// CycleCheck reports whether a proposed reference would close a cycle.
type CycleCheck struct {
	WouldCycle bool
	Path       []string
}

type blockMapKey struct {
	Namespace string
	DocID     string
	BlockID   string
}

func (k blockMapKey) String() string {
	return strings.Join([]string{k.Namespace, k.DocID, k.BlockID}, "\x00")
}

type snapshotData struct {
	Version         int                         `json:"version"`
	Config          LedgerConfig                `json:"config"`
	NextReferenceID int                         `json:"next_reference_id"`
	Blocks          map[string]Block            `json:"blocks"`
	References      map[string]ContentReference `json:"references"`
	Positions       map[string]string           `json:"positions"`
	Graph           map[string][]string         `json:"graph"`
}

// CollabTransclusionLedger owns blocks, references and the reference graph.
type CollabTransclusionLedger struct {
	mu  sync.Mutex
	cfg LedgerConfig

	blocks     map[string]Block
	blockNodes map[string]string
	references map[string]ContentReference
	positions  map[string]string
	graph      map[string]map[string]struct{}

	nextReferenceID int
}

// NewCollabTransclusionLedger builds an empty ledger with the given limits.
func NewCollabTransclusionLedger(cfg LedgerConfig) *CollabTransclusionLedger {
	return &CollabTransclusionLedger{
		cfg:        cfg,
		blocks:     make(map[string]Block),
		blockNodes: make(map[string]string),
		references: make(map[string]ContentReference),
		positions:  make(map[string]string),
		graph:      make(map[string]map[string]struct{}),
	}
}

// Config returns the limits the ledger was built with.
func (l *CollabTransclusionLedger) Config() LedgerConfig {
	return l.cfg
}

func (l *CollabTransclusionLedger) ensureStateLocked() {
	if l.blocks == nil {
		l.blocks = make(map[string]Block)
	}
	if l.blockNodes == nil {
		l.blockNodes = make(map[string]string)
	}
	if l.references == nil {
		l.references = make(map[string]ContentReference)
	}
	if l.positions == nil {
		l.positions = make(map[string]string)
	}
	if l.graph == nil {
		l.graph = make(map[string]map[string]struct{})
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func graphNodeKey(docID, blockID string) string {
	return docID + "\x00" + blockID
}

func graphNodeLabel(key string) string {
	parts := strings.SplitN(key, "\x00", 2)
	if len(parts) != 2 {
		return key
	}
	return parts[0] + "/" + parts[1]
}

func positionMapKey(targetDocID, targetPosition string) string {
	return targetDocID + "\x00" + targetPosition
}

func blockKeyFor(block Block) string {
	return blockMapKey{
		Namespace: block.Namespace,
		DocID:     block.DocID,
		BlockID:   block.BlockID,
	}.String()
}

func validReferenceState(state string) bool {
	switch state {
	case ReferenceStatePending, ReferenceStateLive, ReferenceStateSnapshot, ReferenceStateDetached:
		return true
	default:
		return false
	}
}

func (l *CollabTransclusionLedger) blockLocked(docID, blockID string) (Block, bool) {
	key, ok := l.blockNodes[graphNodeKey(docID, blockID)]
	if !ok {
		return Block{}, false
	}
	block, ok := l.blocks[key]
	return block, ok
}

func (l *CollabTransclusionLedger) newReferenceIDLocked() string {
	for {
		l.nextReferenceID++
		referenceID := fmt.Sprintf("ref-%d", l.nextReferenceID)
		if _, exists := l.references[referenceID]; !exists {
			return referenceID
		}
	}
}

func (l *CollabTransclusionLedger) addGraphEdgeLocked(targetDocID, targetBlockID, sourceDocID, sourceBlockID string) {
	target := graphNodeKey(targetDocID, targetBlockID)
	source := graphNodeKey(sourceDocID, sourceBlockID)
	if l.graph[target] == nil {
		l.graph[target] = make(map[string]struct{})
	}
	l.graph[target][source] = struct{}{}
}

func (l *CollabTransclusionLedger) removeGraphEdgeLocked(reference ContentReference) {
	if reference.SourceDocID == "" || reference.SourceBlockID == "" {
		return
	}
	target := graphNodeKey(reference.TargetDocID, reference.TargetBlockID)
	source := graphNodeKey(reference.SourceDocID, reference.SourceBlockID)
	if neighbors, ok := l.graph[target]; ok {
		delete(neighbors, source)
		if len(neighbors) == 0 {
			delete(l.graph, target)
		}
	}
}

// shortestGraphPathLocked returns the shortest directed path from start to
// goal. Graph edges point from a target block to its source block.
func (l *CollabTransclusionLedger) shortestGraphPathLocked(start, goal string) []string {
	if start == goal {
		return []string{start}
	}

	parent := map[string]string{start: ""}
	queue := []string{start}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current == goal {
			break
		}

		neighbors := make([]string, 0, len(l.graph[current]))
		for next := range l.graph[current] {
			neighbors = append(neighbors, next)
		}
		sort.Strings(neighbors)

		for _, next := range neighbors {
			if _, seen := parent[next]; seen {
				continue
			}
			parent[next] = current
			queue = append(queue, next)
		}
	}

	if _, reached := parent[goal]; !reached {
		return nil
	}

	path := make([]string, 0)
	for current := goal; current != ""; current = parent[current] {
		path = append(path, current)
	}
	for left, right := 0, len(path)-1; left < right; left, right = left+1, right-1 {
		path[left], path[right] = path[right], path[left]
	}
	return path
}

// cyclePathLocked checks whether a proposed target->source edge closes a
// cycle. It never mutates the graph.
func (l *CollabTransclusionLedger) cyclePathLocked(targetDocID, targetBlockID, sourceDocID, sourceBlockID string) (bool, []string) {
	target := graphNodeKey(targetDocID, targetBlockID)
	source := graphNodeKey(sourceDocID, sourceBlockID)
	targetLabel := graphNodeLabel(target)

	if target == source {
		return true, []string{targetLabel, targetLabel}
	}

	existingPath := l.shortestGraphPathLocked(source, target)
	if existingPath == nil {
		return false, nil
	}

	cyclePath := make([]string, 0, len(existingPath)+2)
	cyclePath = append(cyclePath, targetLabel)
	for _, node := range existingPath {
		cyclePath = append(cyclePath, graphNodeLabel(node))
	}
	cyclePath = append(cyclePath, targetLabel)
	return true, cyclePath
}

func graphHasCycle(graph map[string]map[string]struct{}) bool {
	indegree := make(map[string]int)
	nodes := make(map[string]struct{})

	for from, neighbors := range graph {
		nodes[from] = struct{}{}
		if _, ok := indegree[from]; !ok {
			indegree[from] = 0
		}
		for to := range neighbors {
			nodes[to] = struct{}{}
			indegree[to]++
		}
	}

	queue := make([]string, 0)
	for node := range nodes {
		if indegree[node] == 0 {
			queue = append(queue, node)
		}
	}
	sort.Strings(queue)

	removed := 0
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		removed++

		neighbors := make([]string, 0, len(graph[current]))
		for next := range graph[current] {
			neighbors = append(neighbors, next)
		}
		sort.Strings(neighbors)
		for _, next := range neighbors {
			indegree[next]--
			if indegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}

	return removed != len(nodes)
}

// RegisterBlock adds one block to the ledger.
func (l *CollabTransclusionLedger) RegisterBlock(block Block) (Block, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	if isBlank(block.DocID) || isBlank(block.BlockID) || isBlank(block.Namespace) {
		return Block{}, ErrInvalidBlock
	}

	key := blockKeyFor(block)
	if _, exists := l.blocks[key]; exists {
		return Block{}, ErrBlockExists
	}
	if l.cfg.MaxBlocks > 0 && len(l.blocks) >= l.cfg.MaxBlocks {
		return Block{}, ErrBlockLimit
	}

	block.Generation = 1
	block.Available = true
	l.blocks[key] = block

	node := graphNodeKey(block.DocID, block.BlockID)
	if _, exists := l.blockNodes[node]; !exists {
		l.blockNodes[node] = key
	}

	return block, nil
}

func validateCreateRequest(req ReferenceRequest) (bool, error) {
	if isBlank(req.TargetDocID) || isBlank(req.TargetBlockID) || isBlank(req.TargetPosition) {
		return false, ErrInvalidReference
	}

	sourceDocBlank := isBlank(req.SourceDocID)
	sourceBlockBlank := isBlank(req.SourceBlockID)
	if sourceDocBlank != sourceBlockBlank {
		return false, ErrInvalidReference
	}
	return !sourceDocBlank, nil
}

func sameRequestedSource(reference ContentReference, req ReferenceRequest, hasSource bool) bool {
	if !hasSource {
		return reference.SourceDocID == "" && reference.SourceBlockID == ""
	}
	return reference.SourceDocID == req.SourceDocID && reference.SourceBlockID == req.SourceBlockID
}

// CreateReference creates a pending or live reference at a target position.
func (l *CollabTransclusionLedger) CreateReference(req ReferenceRequest) (ContentReference, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	hasSource, err := validateCreateRequest(req)
	if err != nil {
		return ContentReference{}, err
	}

	positionKey := positionMapKey(req.TargetDocID, req.TargetPosition)
	if existingID, exists := l.positions[positionKey]; exists {
		existing := l.references[existingID]
		if sameRequestedSource(existing, req, hasSource) {
			return existing, nil
		}
		return ContentReference{}, ErrPositionOccupied
	}

	if l.cfg.MaxReferences > 0 && len(l.references) >= l.cfg.MaxReferences {
		return ContentReference{}, ErrReferenceLimit
	}

	if _, targetExists := l.blockLocked(req.TargetDocID, req.TargetBlockID); !targetExists {
		return ContentReference{}, ErrBlockNotFound
	}

	var sourceBlock Block
	if hasSource {
		var sourceExists bool
		sourceBlock, sourceExists = l.blockLocked(req.SourceDocID, req.SourceBlockID)
		if !sourceExists {
			return ContentReference{}, ErrBlockNotFound
		}

		if wouldCycle, _ := l.cyclePathLocked(
			req.TargetDocID, req.TargetBlockID,
			req.SourceDocID, req.SourceBlockID,
		); wouldCycle {
			return ContentReference{}, ErrCycle
		}
	}

	referenceID := l.newReferenceIDLocked()
	reference := ContentReference{
		ReferenceID:    referenceID,
		TargetDocID:    req.TargetDocID,
		TargetBlockID:  req.TargetBlockID,
		TargetPosition: req.TargetPosition,
		State:          ReferenceStatePending,
	}

	if hasSource {
		reference.SourceDocID = req.SourceDocID
		reference.SourceBlockID = req.SourceBlockID
		reference.State = ReferenceStateLive
		reference.Generation = sourceBlock.Generation
		reference.Content = sourceBlock.Content
		l.addGraphEdgeLocked(
			req.TargetDocID, req.TargetBlockID,
			req.SourceDocID, req.SourceBlockID,
		)
	}

	l.references[referenceID] = reference
	l.positions[positionKey] = referenceID
	return reference, nil
}

// BindSource attaches a source block to a pending reference.
func (l *CollabTransclusionLedger) BindSource(referenceID, sourceDocID, sourceBlockID string) (ContentReference, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	reference, ok := l.references[referenceID]
	if !ok {
		return ContentReference{}, ErrReferenceNotFound
	}
	if reference.State != ReferenceStatePending {
		return ContentReference{}, ErrStateConflict
	}
	if isBlank(sourceDocID) || isBlank(sourceBlockID) {
		return ContentReference{}, ErrInvalidReference
	}

	sourceBlock, ok := l.blockLocked(sourceDocID, sourceBlockID)
	if !ok {
		return ContentReference{}, ErrBlockNotFound
	}

	positionKey := positionMapKey(reference.TargetDocID, reference.TargetPosition)
	if occupantID, exists := l.positions[positionKey]; exists && occupantID != referenceID {
		occupant := l.references[occupantID]
		if occupant.SourceDocID == sourceDocID && occupant.SourceBlockID == sourceBlockID {
			return occupant, nil
		}
		return ContentReference{}, ErrPositionOccupied
	}

	if wouldCycle, _ := l.cyclePathLocked(
		reference.TargetDocID, reference.TargetBlockID,
		sourceDocID, sourceBlockID,
	); wouldCycle {
		return ContentReference{}, ErrCycle
	}

	reference.SourceDocID = sourceDocID
	reference.SourceBlockID = sourceBlockID
	reference.State = ReferenceStateLive
	reference.Generation = sourceBlock.Generation
	reference.Content = sourceBlock.Content
	l.references[referenceID] = reference
	l.addGraphEdgeLocked(
		reference.TargetDocID, reference.TargetBlockID,
		sourceDocID, sourceBlockID,
	)

	return reference, nil
}

// DetectCycle reports whether the proposed reference would close a cycle.
func (l *CollabTransclusionLedger) DetectCycle(req ReferenceRequest) (CycleCheck, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	if isBlank(req.SourceDocID) || isBlank(req.SourceBlockID) ||
		isBlank(req.TargetDocID) || isBlank(req.TargetBlockID) {
		return CycleCheck{}, ErrInvalidReference
	}

	wouldCycle, path := l.cyclePathLocked(
		req.TargetDocID, req.TargetBlockID,
		req.SourceDocID, req.SourceBlockID,
	)
	return CycleCheck{WouldCycle: wouldCycle, Path: path}, nil
}

// PropagateUpdate advances the source generation and updates live references.
func (l *CollabTransclusionLedger) PropagateUpdate(sourceDocID, sourceBlockID, content string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	block, ok := l.blockLocked(sourceDocID, sourceBlockID)
	if !ok {
		return 0, ErrBlockNotFound
	}
	if !block.Available {
		return 0, ErrSourceUnavailable
	}

	block.Generation++
	block.Content = content
	l.blocks[l.blockNodes[graphNodeKey(sourceDocID, sourceBlockID)]] = block

	updated := 0
	for referenceID, reference := range l.references {
		if reference.State != ReferenceStateLive {
			continue
		}
		if reference.SourceDocID != sourceDocID || reference.SourceBlockID != sourceBlockID {
			continue
		}

		reference.Generation = block.Generation
		reference.Content = block.Content
		l.references[referenceID] = reference
		updated++
	}

	return updated, nil
}

// SnapshotReference freezes a live reference into a read-only snapshot.
func (l *CollabTransclusionLedger) SnapshotReference(referenceID string) (ContentReference, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	reference, ok := l.references[referenceID]
	if !ok {
		return ContentReference{}, ErrReferenceNotFound
	}

	switch reference.State {
	case ReferenceStatePending:
		return ContentReference{}, ErrReferencePending
	case ReferenceStateDetached:
		return ContentReference{}, ErrReferenceDetached
	case ReferenceStateSnapshot:
		return reference, nil
	case ReferenceStateLive:
		if source, ok := l.blockLocked(reference.SourceDocID, reference.SourceBlockID); ok {
			reference.Content = source.Content
			reference.Generation = source.Generation
		}
		reference.State = ReferenceStateSnapshot
		l.references[referenceID] = reference
		return reference, nil
	default:
		return ContentReference{}, ErrStateConflict
	}
}

// Detach removes a reference from its target position.
func (l *CollabTransclusionLedger) Detach(referenceID, reason string) (ContentReference, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	reference, ok := l.references[referenceID]
	if !ok {
		return ContentReference{}, ErrReferenceNotFound
	}
	if reference.State == ReferenceStateDetached {
		return ContentReference{}, ErrStateConflict
	}

	reference.State = ReferenceStateDetached
	reference.DetachReason = reason
	l.references[referenceID] = reference

	positionKey := positionMapKey(reference.TargetDocID, reference.TargetPosition)
	if occupantID, exists := l.positions[positionKey]; exists && occupantID == referenceID {
		delete(l.positions, positionKey)
	}
	l.removeGraphEdgeLocked(reference)

	return reference, nil
}

// ListReferences returns the references of one target document by position.
func (l *CollabTransclusionLedger) ListReferences(targetDocID string) []ContentReference {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	result := make([]ContentReference, 0)
	for _, reference := range l.references {
		if reference.TargetDocID == targetDocID && reference.State != ReferenceStateDetached {
			result = append(result, reference)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].TargetPosition != result[j].TargetPosition {
			return result[i].TargetPosition < result[j].TargetPosition
		}
		return result[i].ReferenceID < result[j].ReferenceID
	})
	return result
}

// Resolve returns the content a reader should see for one reference.
func (l *CollabTransclusionLedger) Resolve(referenceID string) (ResolvedContent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	reference, ok := l.references[referenceID]
	if !ok {
		return ResolvedContent{}, ErrReferenceNotFound
	}

	switch reference.State {
	case ReferenceStatePending:
		return ResolvedContent{}, ErrReferencePending
	case ReferenceStateDetached:
		return ResolvedContent{}, ErrReferenceDetached
	case ReferenceStateSnapshot:
		return ResolvedContent{
			ReferenceID: reference.ReferenceID,
			Content:     reference.Content,
			Generation:  reference.Generation,
			Mode:        ModeSnapshot,
			ReadOnly:    true,
		}, nil
	case ReferenceStateLive:
		content := reference.Content
		generation := reference.Generation
		if source, ok := l.blockLocked(reference.SourceDocID, reference.SourceBlockID); ok {
			content = source.Content
			generation = source.Generation
		}
		return ResolvedContent{
			ReferenceID: reference.ReferenceID,
			Content:     content,
			Generation:  generation,
			Mode:        ModeLive,
			ReadOnly:    false,
		}, nil
	default:
		return ResolvedContent{}, ErrStateConflict
	}
}

// MarkSourceUnavailable degrades live references of one source to snapshots.
func (l *CollabTransclusionLedger) MarkSourceUnavailable(sourceDocID, sourceBlockID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	block, ok := l.blockLocked(sourceDocID, sourceBlockID)
	if !ok {
		return 0, ErrBlockNotFound
	}

	block.Available = false
	blockKey := l.blockNodes[graphNodeKey(sourceDocID, sourceBlockID)]
	l.blocks[blockKey] = block

	degraded := 0
	for referenceID, reference := range l.references {
		if reference.State != ReferenceStateLive {
			continue
		}
		if reference.SourceDocID != sourceDocID || reference.SourceBlockID != sourceBlockID {
			continue
		}

		reference.State = ReferenceStateSnapshot
		reference.Content = block.Content
		reference.Generation = block.Generation
		l.references[referenceID] = reference
		degraded++
	}

	return degraded, nil
}

// Reference returns one reference by identifier.
func (l *CollabTransclusionLedger) Reference(referenceID string) (ContentReference, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	reference, ok := l.references[referenceID]
	return reference, ok
}

// Snapshot serialises blocks, references and graph state.
func (l *CollabTransclusionLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	graphDTO := make(map[string][]string, len(l.graph))
	for target, neighbors := range l.graph {
		paths := make([]string, 0, len(neighbors))
		for source := range neighbors {
			paths = append(paths, graphNodeLabel(source))
		}
		sort.Strings(paths)
		graphDTO[graphNodeLabel(target)] = paths
	}

	payload := snapshotData{
		Version:         snapshotVersion,
		Config:          l.cfg,
		NextReferenceID: l.nextReferenceID,
		Blocks:          l.blocks,
		References:      l.references,
		Positions:       l.positions,
		Graph:           graphDTO,
	}
	return json.Marshal(payload)
}

// Restore replaces the ledger content with a snapshot payload.
func (l *CollabTransclusionLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	var payload snapshotData
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Blocks == nil || payload.References == nil {
		return ErrBadSnapshot
	}

	blocks := make(map[string]Block, len(payload.Blocks))
	blockNodes := make(map[string]string)
	blockKeys := make([]string, 0, len(payload.Blocks))
	for key := range payload.Blocks {
		blockKeys = append(blockKeys, key)
	}
	sort.Strings(blockKeys)

	for _, key := range blockKeys {
		block := payload.Blocks[key]
		if key != blockKeyFor(block) ||
			isBlank(block.DocID) || isBlank(block.BlockID) || isBlank(block.Namespace) {
			return ErrBadSnapshot
		}
		blocks[key] = block

		node := graphNodeKey(block.DocID, block.BlockID)
		if _, exists := blockNodes[node]; !exists {
			blockNodes[node] = key
		}
	}

	references := make(map[string]ContentReference, len(payload.References))
	positions := make(map[string]string)
	graph := make(map[string]map[string]struct{})
	referenceIDs := make([]string, 0, len(payload.References))
	for referenceID := range payload.References {
		referenceIDs = append(referenceIDs, referenceID)
	}
	sort.Strings(referenceIDs)

	for _, referenceID := range referenceIDs {
		reference := payload.References[referenceID]
		if reference.ReferenceID != referenceID || !validReferenceState(reference.State) {
			return ErrBadSnapshot
		}
		if isBlank(reference.TargetDocID) || isBlank(reference.TargetBlockID) || isBlank(reference.TargetPosition) {
			return ErrBadSnapshot
		}
		if _, ok := blockNodes[graphNodeKey(reference.TargetDocID, reference.TargetBlockID)]; !ok {
			return ErrBadSnapshot
		}

		switch reference.State {
		case ReferenceStatePending:
			if reference.SourceDocID != "" || reference.SourceBlockID != "" ||
				reference.Generation != 0 || reference.Content != "" {
				return ErrBadSnapshot
			}
		case ReferenceStateLive, ReferenceStateSnapshot:
			if isBlank(reference.SourceDocID) || isBlank(reference.SourceBlockID) {
				return ErrBadSnapshot
			}
			if _, ok := blockNodes[graphNodeKey(reference.SourceDocID, reference.SourceBlockID)]; !ok {
				return ErrBadSnapshot
			}
			l.addRestoredGraphEdge(graph, reference)
		case ReferenceStateDetached:
			// A detached record may have been pending or bound. Its edge is no
			// longer part of the active graph or position index.
		}

		if reference.State != ReferenceStateDetached {
			positionKey := positionMapKey(reference.TargetDocID, reference.TargetPosition)
			if occupantID, exists := positions[positionKey]; exists && occupantID != referenceID {
				return ErrBadSnapshot
			}
			positions[positionKey] = referenceID
		}

		references[referenceID] = reference
	}

	if graphHasCycle(graph) {
		return ErrBadSnapshot
	}
	if payload.NextReferenceID < 0 {
		return ErrBadSnapshot
	}

	l.blocks = blocks
	l.blockNodes = blockNodes
	l.references = references
	l.positions = positions
	l.graph = graph
	l.nextReferenceID = payload.NextReferenceID
	return nil
}

func (l *CollabTransclusionLedger) addRestoredGraphEdge(graph map[string]map[string]struct{}, reference ContentReference) {
	target := graphNodeKey(reference.TargetDocID, reference.TargetBlockID)
	source := graphNodeKey(reference.SourceDocID, reference.SourceBlockID)
	if graph[target] == nil {
		graph[target] = make(map[string]struct{})
	}
	graph[target][source] = struct{}{}
}
