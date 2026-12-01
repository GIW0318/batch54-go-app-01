package task

import "errors"

// 清理计划对外返回的业务错误。
var (
	ErrNotImplemented   = errors.New("not implemented")
	ErrInvalidKey       = errors.New("invalid key")
	ErrInvalidValue     = errors.New("invalid value")
	ErrInvalidPlanID    = errors.New("invalid plan id")
	ErrEmptyManifest    = errors.New("empty manifest")
	ErrPlanExists       = errors.New("plan already exists")
	ErrPlanNotFound     = errors.New("plan not found")
	ErrKeyLimit         = errors.New("manifest key limit reached")
	ErrActivePlanLimit  = errors.New("active plan limit reached")
	ErrManifestFrozen   = errors.New("manifest frozen")
	ErrPlanNotFrozen    = errors.New("plan not frozen")
	ErrPlanAborted      = errors.New("plan aborted")
	ErrPlanCompleted    = errors.New("plan completed")
	ErrStateConflict    = errors.New("state conflict")
	ErrBatchOutOfRange  = errors.New("batch out of range")
	ErrManifestAborted  = errors.New("manifest of aborted plan")
	ErrPlanNotCompleted = errors.New("plan not completed")
	ErrBadSnapshot      = errors.New("bad snapshot")
)

// PlanState 是清理计划的推进状态。
type PlanState string

const (
	PlanDraft     PlanState = "draft"
	PlanFrozen    PlanState = "frozen"
	PlanPurging   PlanState = "purging"
	PlanCompleted PlanState = "completed"
	PlanAborted   PlanState = "aborted"
)

// KeyState 是单个缓存键在清理流程里的状态。
type KeyState string

const (
	KeyPending KeyState = "pending"
	KeyMarked  KeyState = "marked"
	KeyDeleted KeyState = "deleted"
)

// 读请求看到的三种结果。
const (
	ReadHit     = "hit"
	ReadMiss    = "miss"
	ReadPurging = "purging"
)

// PurgeConfig 保存清单与批次容量上限。
type PurgeConfig struct {
	MaxKeys        int
	BatchSize      int
	MaxActivePlans int
}

// PurgeSpec 是创建清理计划时的输入。
type PurgeSpec struct {
	PlanID string
	Tag    string
	Keys   []string
}

// PurgePlan 是清理计划的对外快照。
type PurgePlan struct {
	PlanID     string
	Tag        string
	State      PlanState
	Generation int
	KeyCount   int
}

// BatchOutcome 是一批标记或删除的结果。
type BatchOutcome struct {
	PlanID  string
	Batch   int
	Marked  int
	Deleted int
	Skipped int
}

// PurgeProgress 是清理计划的进度。
type PurgeProgress struct {
	PlanID    string
	State     PlanState
	Total     int
	Marked    int
	Deleted   int
	NextBatch int
	Batches   int
}

// ReadResult 是一次读请求的结果。
type ReadResult struct {
	Key     string
	Status  string
	Value   string
	Version int
}

// KeyStatus 是键的清理标记状态。
type KeyStatus struct {
	Key     string
	State   KeyState
	Version int
	PlanID  string
}

// CachePurgeManifest 维护缓存值、清理清单与批次进度。
type CachePurgeManifest struct {
	cfg     PurgeConfig
	values  map[string]string
	version map[string]int
	plans   map[string]*PurgePlan
	keys    map[string][]string
	marks   map[string]*KeyStatus
}

// NewCachePurgeManifest 按给定配置创建清理计划管理器。
func NewCachePurgeManifest(cfg PurgeConfig) *CachePurgeManifest {
	return &CachePurgeManifest{cfg: cfg}
}

// Config 返回配置。
func (m *CachePurgeManifest) Config() PurgeConfig {
	return PurgeConfig{}
}

// Write 写入一个缓存值并返回值版本。
func (m *CachePurgeManifest) Write(key, value string) (int, error) {
	return 0, ErrNotImplemented
}

// Read 按清理标记返回命中、未命中或清理中。
func (m *CachePurgeManifest) Read(key string) (ReadResult, error) {
	return ReadResult{}, ErrNotImplemented
}

// CreatePlan 创建一份清理计划草稿。
func (m *CachePurgeManifest) CreatePlan(spec PurgeSpec) (PurgePlan, error) {
	return PurgePlan{}, ErrNotImplemented
}

// Freeze 冻结清单并记录键代际。
func (m *CachePurgeManifest) Freeze(planID string) (PurgePlan, error) {
	return PurgePlan{}, ErrNotImplemented
}

// AppendKeys 尝试向清单追加键。
func (m *CachePurgeManifest) AppendKeys(planID string, keys []string) (PurgePlan, error) {
	return PurgePlan{}, ErrNotImplemented
}

// Manifest 返回冻结清单。
func (m *CachePurgeManifest) Manifest(planID string) ([]string, error) {
	return nil, ErrNotImplemented
}

// MarkBatch 标记一批键。
func (m *CachePurgeManifest) MarkBatch(planID string, batch int) (BatchOutcome, error) {
	return BatchOutcome{}, ErrNotImplemented
}

// DeleteBatch 删除一批已标记的键。
func (m *CachePurgeManifest) DeleteBatch(planID string, batch int) (BatchOutcome, error) {
	return BatchOutcome{}, ErrNotImplemented
}

// Abort 中止计划并保留清单。
func (m *CachePurgeManifest) Abort(planID string) (PurgePlan, error) {
	return PurgePlan{}, ErrNotImplemented
}

// Resume 从下一未完成批次继续清理。
func (m *CachePurgeManifest) Resume(planID string) (PurgeProgress, error) {
	return PurgeProgress{}, ErrNotImplemented
}

// Progress 返回当前进度。
func (m *CachePurgeManifest) Progress(planID string) (PurgeProgress, error) {
	return PurgeProgress{}, ErrNotImplemented
}

// KeyState 返回键的清理状态。
func (m *CachePurgeManifest) KeyState(key string) (KeyStatus, bool) {
	return KeyStatus{}, false
}

// ReuseManifest 用已完成计划的清单创建新计划。
func (m *CachePurgeManifest) ReuseManifest(planID, newPlanID string) (PurgePlan, error) {
	return PurgePlan{}, ErrNotImplemented
}

// ActivePlans 返回尚未结束的计划数。
func (m *CachePurgeManifest) ActivePlans() int {
	return 0
}

// Snapshot 导出计划与键状态。
func (m *CachePurgeManifest) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore 从导出内容恢复。
func (m *CachePurgeManifest) Restore(data []byte) error {
	return ErrNotImplemented
}
