package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// Node lifecycle states.
const (
	NodeStateFresh   = "fresh"
	NodeStateStale   = "stale"
	NodeStateReady   = "ready"
	NodeStateRunning = "running"
	NodeStateFailed  = "failed"
	NodeStateSkipped = "skipped"
)

// Output generation states.
const (
	GenerationStateValid      = "valid"
	GenerationStateSuperseded = "superseded"
)

// GraphConfig carries the hard limits of the dependency graph.
type GraphConfig struct {
	MaxNodes int
}

// OutputGeneration is one committed output of a job node.
type OutputGeneration struct {
	NodeID      string
	Number      int
	Fingerprint string
	State       string
	SubmitSeq   int
	Duplicate   bool
}

// DependencyNode is one job node together with its edges and current output.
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

// RunTicket is handed out when a node starts running.
type RunTicket struct {
	RunID          string
	NodeID         string
	BaseGeneration int
	DependsOn      map[string]int
}

// JobDependencyGeneration owns the job graph, its generations and its runs.
type JobDependencyGeneration struct {
	cfg GraphConfig
}

// NewJobDependencyGeneration builds an empty graph with the given limits.
func NewJobDependencyGeneration(cfg GraphConfig) *JobDependencyGeneration {
	return &JobDependencyGeneration{cfg: cfg}
}

// Config returns the limits the graph was built with.
func (g *JobDependencyGeneration) Config() GraphConfig {
	return g.cfg
}

// RegisterNode adds a node in fresh state with no output generation.
func (g *JobDependencyGeneration) RegisterNode(nodeID string) (DependencyNode, error) {
	return DependencyNode{}, errNotImplemented
}

// AddDependency declares that nodeID consumes the output of upstreamID.
func (g *JobDependencyGeneration) AddDependency(nodeID, upstreamID string) error {
	return errNotImplemented
}

// SubmitOutput commits an externally produced output and returns its generation.
func (g *JobDependencyGeneration) SubmitOutput(nodeID, fingerprint string) (OutputGeneration, error) {
	return OutputGeneration{}, errNotImplemented
}

// PropagateInvalidation marks every transitive downstream node as stale.
func (g *JobDependencyGeneration) PropagateInvalidation(nodeID string) (int, error) {
	return 0, errNotImplemented
}

// ReadyNodes returns the identifiers of nodes that can be started.
func (g *JobDependencyGeneration) ReadyNodes() []string {
	return nil
}

// StartNode begins a run and snapshots the input generations.
func (g *JobDependencyGeneration) StartNode(nodeID string) (RunTicket, error) {
	return RunTicket{}, errNotImplemented
}

// SubmitResult commits the output produced by one run if its inputs are unchanged.
func (g *JobDependencyGeneration) SubmitResult(nodeID, runID, fingerprint string) (OutputGeneration, error) {
	return OutputGeneration{}, errNotImplemented
}

// FailNode closes a run as failed and records the reason.
func (g *JobDependencyGeneration) FailNode(nodeID, runID, reason string) (DependencyNode, error) {
	return DependencyNode{}, errNotImplemented
}

// SkipNode takes a node out of the current round without touching its output.
func (g *JobDependencyGeneration) SkipNode(nodeID string) (DependencyNode, error) {
	return DependencyNode{}, errNotImplemented
}

// Node returns a copy of one node.
func (g *JobDependencyGeneration) Node(nodeID string) (DependencyNode, bool) {
	return DependencyNode{}, false
}

// Generations returns the committed output generations of one node in order.
func (g *JobDependencyGeneration) Generations(nodeID string) []OutputGeneration {
	return nil
}

// Snapshot serialises nodes, edges, generations and run state.
func (g *JobDependencyGeneration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the graph content with a snapshot payload.
func (g *JobDependencyGeneration) Restore(data []byte) error {
	return errNotImplemented
}
