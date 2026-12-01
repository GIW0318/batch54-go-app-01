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
	ErrInvalidNodeID      = errors.New("invalid node id")
	ErrNodeExists         = errors.New("node already registered")
	ErrNodeNotFound       = errors.New("node not found")
	ErrNodeLimit          = errors.New("node limit reached")
	ErrSelfDependency     = errors.New("node cannot depend on itself")
	ErrCycle              = errors.New("dependency cycle")
	ErrDependencyExists   = errors.New("dependency already declared")
	ErrDependencyNotFound = errors.New("dependency not found")
	ErrNotReady           = errors.New("node is not ready")
	ErrAlreadyRunning     = errors.New("node is already running")
	ErrNotRunning         = errors.New("node is not running")
	ErrRunMismatch        = errors.New("run id mismatch")
	ErrGenerationChanged  = errors.New("dependency generation changed")
	ErrBadSnapshot        = errors.New("malformed dependency snapshot")
)

const (
	NodeStateFresh   = "fresh"
	NodeStateStale   = "stale"
	NodeStateReady   = "ready"
	NodeStateRunning = "running"
	NodeStateFailed  = "failed"
	NodeStateSkipped = "skipped"
)

const (
	GenerationStateValid      = "valid"
	GenerationStateSuperseded = "superseded"
)

const (
	snapshotSchema  = "gsb-batch54-go-app-job-01"
	snapshotVersion = 1
)

type GraphConfig struct {
	MaxNodes int
}

type OutputGeneration struct {
	NodeID      string
	Number      int
	Fingerprint string
	State       string
	SubmitSeq   int
	Duplicate   bool
}

type DependencyNode struct {
	ID            string
	Upstreams     []string
	Downstreams   []string
	State         string
	Generation    int
	Fingerprint   string
	DependsOn     map[string]int
	RunID         string
	Invalid       bool
	FailureReason string
	SkipReason    string
}

type RunTicket struct {
	RunID          string
	NodeID         string
	BaseGeneration int
	DependsOn      map[string]int
}

type graphNode struct {
	record DependencyNode
}

type snapshotPayload struct {
	Schema      string                        `json:"schema"`
	Version     int                           `json:"version"`
	Config      GraphConfig                   `json:"config"`
	RunSeq      int64                         `json:"run_seq"`
	Nodes       []DependencyNode              `json:"nodes"`
	Generations map[string][]OutputGeneration `json:"generations"`
	Runs        []RunTicket                   `json:"runs"`
}

type JobDependencyGeneration struct {
	mu          sync.RWMutex
	cfg         GraphConfig
	nodes       map[string]*graphNode
	generations map[string][]OutputGeneration
	runs        map[string]RunTicket
	runSeq      int64
}

func NewJobDependencyGeneration(cfg GraphConfig) *JobDependencyGeneration {
	return &JobDependencyGeneration{
		cfg:         cfg,
		nodes:       make(map[string]*graphNode),
		generations: make(map[string][]OutputGeneration),
		runs:        make(map[string]RunTicket),
	}
}

func (g *JobDependencyGeneration) Config() GraphConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

func (g *JobDependencyGeneration) RegisterNode(nodeID string) (DependencyNode, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(nodeID) == "" {
		return DependencyNode{}, ErrInvalidNodeID
	}
	if _, exists := g.nodes[nodeID]; exists {
		return DependencyNode{}, ErrNodeExists
	}
	if len(g.nodes) >= g.cfg.MaxNodes {
		return DependencyNode{}, ErrNodeLimit
	}

	node := &graphNode{record: DependencyNode{
		ID:          nodeID,
		Upstreams:   []string{},
		Downstreams: []string{},
		State:       NodeStateFresh,
		DependsOn:   map[string]int{},
	}}
	g.nodes[nodeID] = node
	return cloneDependencyNode(node.record), nil
}

func (g *JobDependencyGeneration) AddDependency(nodeID, upstreamID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.nodes[nodeID]
	if !ok {
		return ErrNodeNotFound
	}
	upstream, ok := g.nodes[upstreamID]
	if !ok {
		return ErrNodeNotFound
	}
	if nodeID == upstreamID {
		return ErrSelfDependency
	}
	if _, exists := target.record.DependsOn[upstreamID]; exists {
		return ErrDependencyExists
	}
	if g.reachesLocked(nodeID, upstreamID) {
		return ErrCycle
	}

	target.record.Upstreams = append(target.record.Upstreams, upstreamID)
	upstream.record.Downstreams = append(upstream.record.Downstreams, nodeID)
	if target.record.DependsOn == nil {
		target.record.DependsOn = make(map[string]int)
	}
	target.record.DependsOn[upstreamID] = upstream.record.Generation
	g.refreshInputStateLocked(target)
	return nil
}

func (g *JobDependencyGeneration) SubmitOutput(nodeID, fingerprint string) (OutputGeneration, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[nodeID]
	if !ok {
		return OutputGeneration{}, ErrNodeNotFound
	}

	if node.record.Generation > 0 && fingerprint == node.record.Fingerprint {
		return g.duplicateGenerationLocked(nodeID), nil
	}

	generation := g.appendGenerationLocked(nodeID, fingerprint, node.record.Generation+1)
	node.record.Generation = generation.Number
	node.record.Fingerprint = fingerprint
	node.record.State = NodeStateFresh
	node.record.Invalid = false
	if _, err := g.propagateLocked(nodeID); err != nil {
		return OutputGeneration{}, err
	}
	return generation, nil
}

func (g *JobDependencyGeneration) PropagateInvalidation(nodeID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.propagateLocked(nodeID)
}

func (g *JobDependencyGeneration) ReadyNodes() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ready := make([]string, 0)
	for nodeID, node := range g.nodes {
		if node.record.State == NodeStateReady && g.inputsAvailableLocked(node) {
			ready = append(ready, nodeID)
		}
	}
	sort.Strings(ready)
	return ready
}

func (g *JobDependencyGeneration) StartNode(nodeID string) (RunTicket, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[nodeID]
	if !ok {
		return RunTicket{}, ErrNodeNotFound
	}
	if node.record.State == NodeStateRunning || node.record.RunID != "" {
		return RunTicket{}, ErrAlreadyRunning
	}
	if node.record.State != NodeStateReady && node.record.State != NodeStateFailed {
		return RunTicket{}, ErrNotReady
	}
	if !g.inputsAvailableLocked(node) {
		return RunTicket{}, ErrNotReady
	}

	dependsOn := g.currentInputGenerationsLocked(node)
	g.runSeq++
	runID := fmt.Sprintf("run-%d", g.runSeq)
	ticket := RunTicket{
		RunID:          runID,
		NodeID:         nodeID,
		BaseGeneration: node.record.Generation,
		DependsOn:      cloneIntMap(dependsOn),
	}
	g.runs[runID] = cloneRunTicket(ticket)
	node.record.RunID = runID
	node.record.State = NodeStateRunning
	node.record.DependsOn = cloneIntMap(dependsOn)
	node.record.FailureReason = ""
	return cloneRunTicket(ticket), nil
}

func (g *JobDependencyGeneration) SubmitResult(nodeID, runID, fingerprint string) (OutputGeneration, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[nodeID]
	if !ok {
		return OutputGeneration{}, ErrNodeNotFound
	}
	ticket, ok := g.runs[runID]
	if !ok || ticket.NodeID != nodeID || node.record.RunID != runID || node.record.State != NodeStateRunning {
		return OutputGeneration{}, ErrRunMismatch
	}

	if g.runInputsChangedLocked(ticket, node) {
		delete(g.runs, runID)
		node.record.RunID = ""
		node.record.State = NodeStateReady
		node.record.Invalid = true
		g.syncDependencyGenerationsLocked(node)
		return OutputGeneration{}, ErrGenerationChanged
	}

	delete(g.runs, runID)
	node.record.RunID = ""
	node.record.State = NodeStateFresh
	node.record.Invalid = false
	node.record.DependsOn = cloneIntMap(ticket.DependsOn)

	if node.record.Generation > 0 && fingerprint == node.record.Fingerprint {
		return g.duplicateGenerationLocked(nodeID), nil
	}

	generation := g.appendGenerationLocked(nodeID, fingerprint, node.record.Generation+1)
	node.record.Generation = generation.Number
	node.record.Fingerprint = fingerprint
	if _, err := g.propagateLocked(nodeID); err != nil {
		return OutputGeneration{}, err
	}
	return generation, nil
}

func (g *JobDependencyGeneration) FailNode(nodeID, runID, reason string) (DependencyNode, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[nodeID]
	if !ok {
		return DependencyNode{}, ErrNodeNotFound
	}
	ticket, ok := g.runs[runID]
	if !ok || ticket.NodeID != nodeID || node.record.RunID != runID || node.record.State != NodeStateRunning {
		return DependencyNode{}, ErrRunMismatch
	}

	delete(g.runs, runID)
	node.record.RunID = ""
	node.record.State = NodeStateFailed
	node.record.FailureReason = reason
	return cloneDependencyNode(node.record), nil
}

func (g *JobDependencyGeneration) SkipNode(nodeID string) (DependencyNode, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[nodeID]
	if !ok {
		return DependencyNode{}, ErrNodeNotFound
	}
	if node.record.State == NodeStateRunning || node.record.RunID != "" {
		return DependencyNode{}, ErrAlreadyRunning
	}

	node.record.State = NodeStateSkipped
	return cloneDependencyNode(node.record), nil
}

func (g *JobDependencyGeneration) Node(nodeID string) (DependencyNode, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	node, ok := g.nodes[nodeID]
	if !ok {
		return DependencyNode{}, false
	}
	return cloneDependencyNode(node.record), true
}

func (g *JobDependencyGeneration) Generations(nodeID string) []OutputGeneration {
	g.mu.RLock()
	defer g.mu.RUnlock()

	history := g.generations[nodeID]
	return append([]OutputGeneration(nil), history...)
}

func (g *JobDependencyGeneration) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	payload := snapshotPayload{
		Schema:      snapshotSchema,
		Version:     snapshotVersion,
		Config:      g.cfg,
		RunSeq:      g.runSeq,
		Nodes:       make([]DependencyNode, 0, len(g.nodes)),
		Generations: make(map[string][]OutputGeneration, len(g.generations)),
		Runs:        make([]RunTicket, 0, len(g.runs)),
	}

	nodeIDs := make([]string, 0, len(g.nodes))
	for nodeID := range g.nodes {
		nodeIDs = append(nodeIDs, nodeID)
	}
	sort.Strings(nodeIDs)
	for _, nodeID := range nodeIDs {
		payload.Nodes = append(payload.Nodes, cloneDependencyNode(g.nodes[nodeID].record))
	}
	for nodeID, history := range g.generations {
		payload.Generations[nodeID] = append([]OutputGeneration(nil), history...)
	}
	for _, ticket := range g.runs {
		payload.Runs = append(payload.Runs, cloneRunTicket(ticket))
	}
	sort.Slice(payload.Runs, func(i, j int) bool {
		return payload.Runs[i].RunID < payload.Runs[j].RunID
	})

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

func (g *JobDependencyGeneration) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	restoredNodes := make(map[string]*graphNode, len(payload.Nodes))
	for _, recorded := range payload.Nodes {
		restoredNodes[recorded.ID] = &graphNode{record: cloneDependencyNode(recorded)}
	}
	restoredGenerations := make(map[string][]OutputGeneration, len(payload.Generations))
	for nodeID, history := range payload.Generations {
		restoredGenerations[nodeID] = append([]OutputGeneration(nil), history...)
	}
	restoredRuns := make(map[string]RunTicket, len(payload.Runs))
	for _, ticket := range payload.Runs {
		restoredRuns[ticket.RunID] = cloneRunTicket(ticket)
	}

	g.cfg = payload.Config
	g.nodes = restoredNodes
	g.generations = restoredGenerations
	g.runs = restoredRuns
	g.runSeq = payload.RunSeq
	return nil
}

func (g *JobDependencyGeneration) reachesLocked(startID, targetID string) bool {
	visited := map[string]struct{}{startID: {}}
	queue := []string{startID}
	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		for _, nextID := range g.nodes[currentID].record.Downstreams {
			if nextID == targetID {
				return true
			}
			if _, seen := visited[nextID]; seen {
				continue
			}
			visited[nextID] = struct{}{}
			queue = append(queue, nextID)
		}
	}
	return false
}

func (g *JobDependencyGeneration) propagateLocked(sourceID string) (int, error) {
	if _, ok := g.nodes[sourceID]; !ok {
		return 0, ErrNodeNotFound
	}

	visited := map[string]struct{}{sourceID: {}}
	queue := []string{sourceID}
	newlyInvalidated := 0

	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		for _, downstreamID := range g.nodes[currentID].record.Downstreams {
			if _, seen := visited[downstreamID]; seen {
				continue
			}
			visited[downstreamID] = struct{}{}
			queue = append(queue, downstreamID)

			downstream := g.nodes[downstreamID]
			if !downstream.record.Invalid {
				downstream.record.Invalid = true
				newlyInvalidated++
			}
			g.syncDependencyGenerationsLocked(downstream)
			g.refreshInputStateLocked(downstream)
		}
	}
	return newlyInvalidated, nil
}

func (g *JobDependencyGeneration) appendGenerationLocked(nodeID, fingerprint string, number int) OutputGeneration {
	history := g.generations[nodeID]
	for index := range history {
		history[index].State = GenerationStateSuperseded
	}
	generation := OutputGeneration{
		NodeID:      nodeID,
		Number:      number,
		Fingerprint: fingerprint,
		State:       GenerationStateValid,
		SubmitSeq:   number,
	}
	history = append(history, generation)
	g.generations[nodeID] = history
	return generation
}

func (g *JobDependencyGeneration) duplicateGenerationLocked(nodeID string) OutputGeneration {
	history := g.generations[nodeID]
	current := history[len(history)-1]
	current.Duplicate = true
	return current
}

func (g *JobDependencyGeneration) currentInputGenerationsLocked(node *graphNode) map[string]int {
	dependsOn := make(map[string]int, len(node.record.Upstreams))
	for _, upstreamID := range node.record.Upstreams {
		if upstream, ok := g.nodes[upstreamID]; ok {
			dependsOn[upstreamID] = upstream.record.Generation
		}
	}
	return dependsOn
}

func (g *JobDependencyGeneration) syncDependencyGenerationsLocked(node *graphNode) {
	if node.record.DependsOn == nil {
		node.record.DependsOn = make(map[string]int)
	}
	for _, upstreamID := range node.record.Upstreams {
		if upstream, ok := g.nodes[upstreamID]; ok {
			node.record.DependsOn[upstreamID] = upstream.record.Generation
		}
	}
}

func (g *JobDependencyGeneration) inputsAvailableLocked(node *graphNode) bool {
	for _, upstreamID := range node.record.Upstreams {
		upstream, ok := g.nodes[upstreamID]
		if !ok || upstream.record.Generation <= 0 {
			return false
		}
	}
	return true
}

func (g *JobDependencyGeneration) refreshInputStateLocked(node *graphNode) {
	if node.record.State == NodeStateRunning || node.record.State == NodeStateSkipped {
		return
	}
	if g.inputsAvailableLocked(node) {
		node.record.State = NodeStateReady
	} else {
		node.record.State = NodeStateStale
	}
}

func (g *JobDependencyGeneration) runInputsChangedLocked(ticket RunTicket, node *graphNode) bool {
	if len(ticket.DependsOn) != len(node.record.Upstreams) {
		return true
	}
	for _, upstreamID := range node.record.Upstreams {
		baseGeneration, ok := ticket.DependsOn[upstreamID]
		if !ok {
			return true
		}
		upstream, exists := g.nodes[upstreamID]
		if !exists || upstream.record.Generation != baseGeneration {
			return true
		}
	}
	for upstreamID := range ticket.DependsOn {
		if !containsString(node.record.Upstreams, upstreamID) {
			return true
		}
	}
	return false
}

func cloneDependencyNode(input DependencyNode) DependencyNode {
	output := input
	output.Upstreams = append([]string(nil), input.Upstreams...)
	output.Downstreams = append([]string(nil), input.Downstreams...)
	output.DependsOn = cloneIntMap(input.DependsOn)
	return output
}

func cloneRunTicket(input RunTicket) RunTicket {
	output := input
	output.DependsOn = cloneIntMap(input.DependsOn)
	return output
}

func cloneIntMap(input map[string]int) map[string]int {
	output := make(map[string]int, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload.Schema != snapshotSchema || payload.Version != snapshotVersion {
		return errors.New("unsupported snapshot format")
	}

	nodesByID := make(map[string]*DependencyNode, len(payload.Nodes))
	for index := range payload.Nodes {
		node := &payload.Nodes[index]
		if strings.TrimSpace(node.ID) == "" {
			return errors.New("snapshot contains blank node id")
		}
		if _, exists := nodesByID[node.ID]; exists {
			return errors.New("snapshot contains duplicate node")
		}
		switch node.State {
		case NodeStateFresh, NodeStateStale, NodeStateReady, NodeStateRunning, NodeStateFailed, NodeStateSkipped:
		default:
			return errors.New("snapshot contains invalid node state")
		}
		if node.Generation < 0 {
			return errors.New("snapshot contains negative generation")
		}
		if node.Generation == 0 && node.Fingerprint != "" {
			return errors.New("snapshot node fingerprint without generation")
		}
		if containsDuplicateStrings(node.Upstreams) || containsDuplicateStrings(node.Downstreams) {
			return errors.New("snapshot contains duplicate edge")
		}
		nodesByID[node.ID] = node
	}

	if payload.Config.MaxNodes > 0 && len(payload.Nodes) > payload.Config.MaxNodes {
		return errors.New("snapshot exceeds configured node limit")
	}

	for _, node := range payload.Nodes {
		for _, upstreamID := range node.Upstreams {
			upstream, ok := nodesByID[upstreamID]
			if !ok || upstreamID == node.ID {
				return errors.New("snapshot contains invalid upstream edge")
			}
			if !containsString(upstream.Downstreams, node.ID) {
				return errors.New("snapshot edges are not reciprocal")
			}
			if _, ok := node.DependsOn[upstreamID]; !ok {
				return errors.New("snapshot dependency generation is missing")
			}
		}
		for _, downstreamID := range node.Downstreams {
			downstream, ok := nodesByID[downstreamID]
			if !ok || downstreamID == node.ID {
				return errors.New("snapshot contains invalid downstream edge")
			}
			if !containsString(downstream.Upstreams, node.ID) {
				return errors.New("snapshot edges are not reciprocal")
			}
		}
		if len(node.DependsOn) != len(node.Upstreams) {
			return errors.New("snapshot dependency map does not match edges")
		}
		for upstreamID, generation := range node.DependsOn {
			if !containsString(node.Upstreams, upstreamID) || generation < 0 {
				return errors.New("snapshot dependency generation is invalid")
			}
		}
	}

	if err := validateAcyclicSnapshot(payload.Nodes); err != nil {
		return err
	}

	for nodeID, history := range payload.Generations {
		node, ok := nodesByID[nodeID]
		if !ok {
			return errors.New("generation history references unknown node")
		}
		for index, generation := range history {
			if generation.NodeID != nodeID || generation.Number != index+1 {
				return errors.New("generation history sequence is invalid")
			}
			if generation.State != GenerationStateValid && generation.State != GenerationStateSuperseded {
				return errors.New("generation state is invalid")
			}
			if generation.SubmitSeq < generation.Number {
				return errors.New("generation submit sequence is invalid")
			}
			if generation.Duplicate {
				return errors.New("stored generation cannot be a duplicate marker")
			}
		}
		if len(history) > 0 {
			latest := history[len(history)-1]
			if node.Generation != latest.Number || node.Fingerprint != latest.Fingerprint || latest.State != GenerationStateValid {
				return errors.New("node current generation does not match history")
			}
			for index := 0; index < len(history)-1; index++ {
				if history[index].State != GenerationStateSuperseded {
					return errors.New("old generation was not superseded")
				}
			}
		} else if node.Generation != 0 {
			return errors.New("node generation has no history")
		}
	}
	for _, node := range payload.Nodes {
		if node.Generation > 0 && len(payload.Generations[node.ID]) == 0 {
			return errors.New("node generation has no history")
		}
	}

	runIDs := make(map[string]struct{}, len(payload.Runs))
	for _, ticket := range payload.Runs {
		if ticket.RunID == "" || ticket.NodeID == "" {
			return errors.New("snapshot contains invalid run ticket")
		}
		if _, exists := runIDs[ticket.RunID]; exists {
			return errors.New("snapshot contains duplicate run id")
		}
		runIDs[ticket.RunID] = struct{}{}
		node, ok := nodesByID[ticket.NodeID]
		if !ok || node.State != NodeStateRunning || node.RunID != ticket.RunID {
			return errors.New("run ticket does not match running node")
		}
		if len(ticket.DependsOn) != len(node.Upstreams) {
			return errors.New("run input snapshot does not match edges")
		}
		for upstreamID, generation := range ticket.DependsOn {
			if _, ok := nodesByID[upstreamID]; !ok || !containsString(node.Upstreams, upstreamID) || generation < 0 {
				return errors.New("run input snapshot is invalid")
			}
		}
		if ticket.BaseGeneration < 0 {
			return errors.New("run base generation is invalid")
		}
	}
	for _, node := range payload.Nodes {
		if node.State == NodeStateRunning {
			if node.RunID == "" {
				return errors.New("running node has no run id")
			}
			if _, ok := runIDs[node.RunID]; !ok {
				return errors.New("running node has no run ticket")
			}
		} else if node.RunID != "" {
			return errors.New("terminal node retains an active run id")
		}
	}
	return nil
}

func validateAcyclicSnapshot(nodes []DependencyNode) error {
	indegree := make(map[string]int, len(nodes))
	adjacency := make(map[string][]string, len(nodes))
	for _, node := range nodes {
		indegree[node.ID] = len(node.Upstreams)
		adjacency[node.ID] = append(adjacency[node.ID], node.Downstreams...)
	}
	queue := make([]string, 0)
	for _, node := range nodes {
		if indegree[node.ID] == 0 {
			queue = append(queue, node.ID)
		}
	}
	processed := 0
	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		processed++
		for _, downstreamID := range adjacency[currentID] {
			indegree[downstreamID]--
			if indegree[downstreamID] == 0 {
				queue = append(queue, downstreamID)
			}
		}
	}
	if processed != len(nodes) {
		return errors.New("snapshot contains dependency cycle")
	}
	return nil
}

func containsDuplicateStrings(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}
