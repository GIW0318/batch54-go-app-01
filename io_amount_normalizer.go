package task

import "errors"

// 多币种导入与分摊计划对外返回的业务错误。
var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrInvalidBatchID  = errors.New("invalid batch id")
	ErrBatchExists     = errors.New("batch already exists")
	ErrBatchNotFound   = errors.New("batch not found")
	ErrEmptyBatch      = errors.New("empty batch")
	ErrInvalidLineID   = errors.New("invalid line id")
	ErrDuplicateLine   = errors.New("duplicate line id")
	ErrLineLimit       = errors.New("line limit reached")
	ErrInvalidAmount   = errors.New("invalid source amount")
	ErrLineNotFound    = errors.New("line not found")
	ErrInvalidRate     = errors.New("invalid rate")
	ErrInvalidRounding = errors.New("invalid rounding mode")
	ErrRateExists      = errors.New("rate already registered")
	ErrRateNotFound    = errors.New("rate not registered")
	ErrRatePinned      = errors.New("rate already pinned")
	ErrRateNotPinned   = errors.New("rate not pinned")
	ErrPlanNotReady    = errors.New("allocation plan not generated")
	ErrLinePosted      = errors.New("line already posted")
	ErrLineFailed      = errors.New("line failed and must be retried")
	ErrBatchCommitted  = errors.New("batch committed")
	ErrUnpostedLines   = errors.New("unposted lines remain")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

// 舍入模式在批次钉住汇率时一并固定。
const (
	RoundingHalfUp = "half_up"
	RoundingFloor  = "floor"
)

// BatchState 是导入批次的推进状态。
type BatchState string

const (
	BatchReceived   BatchState = "received"
	BatchRatePinned BatchState = "rate_pinned"
	BatchPlanned    BatchState = "planned"
	BatchCommitted  BatchState = "committed"
)

// LineState 是分摊行状态。
type LineState string

const (
	LinePending   LineState = "pending"
	LineAllocated LineState = "allocated"
	LinePosted    LineState = "posted"
	LineFailed    LineState = "failed"
)

// NormalizerConfig 保存单批行数上限。
type NormalizerConfig struct {
	MaxLines int
}

// ImportLine 是一行业务数据。
type ImportLine struct {
	LineID       string
	SourceAmount int64
}

// RateSpec 是钉住的汇率与舍入模式。
type RateSpec struct {
	ID          string
	Numerator   int64
	Denominator int64
	Rounding    string
}

// ImportBatch 是导入批次视图。
type ImportBatch struct {
	BatchID     string
	State       BatchState
	RateID      string
	PlanVersion int
	LineCount   int
}

// PlanLine 是分摊计划中的一行。
type PlanLine struct {
	LineID       string
	SourceAmount int64
	TargetAmount int64
	State        LineState
	FailReason   string
}

// AllocationPlan 是按行绑定金额的分摊计划。
type AllocationPlan struct {
	BatchID     string
	Version     int
	RateID      string
	Rounding    string
	Lines       []PlanLine
	TotalTarget int64
}

// PlanSummary 是计划汇总。
type PlanSummary struct {
	TotalTarget int64
	LinesTotal  int64
	LineCount   int
	Posted      int
	Failed      int
}

// ImportExportAmountNormalizer 维护批次、汇率与分摊计划。
type ImportExportAmountNormalizer struct {
	cfg     NormalizerConfig
	batches map[string]*ImportBatch
	rates   map[string]RateSpec
	plans   map[string]*AllocationPlan
}

// NewImportExportAmountNormalizer 按给定配置创建导入服务。
func NewImportExportAmountNormalizer(cfg NormalizerConfig) *ImportExportAmountNormalizer {
	return &ImportExportAmountNormalizer{cfg: cfg}
}

// Config 返回配置。
func (n *ImportExportAmountNormalizer) Config() NormalizerConfig {
	return NormalizerConfig{}
}

// CreateBatch 接受一批导入行。
func (n *ImportExportAmountNormalizer) CreateBatch(batchID string, lines []ImportLine) (ImportBatch, error) {
	return ImportBatch{}, ErrNotImplemented
}

// BatchState 返回批次视图。
func (n *ImportExportAmountNormalizer) BatchState(batchID string) (ImportBatch, bool) {
	return ImportBatch{}, false
}

// RegisterRate 登记一个可被批次钉住的汇率版本。
func (n *ImportExportAmountNormalizer) RegisterRate(rate RateSpec) error {
	return ErrNotImplemented
}

// PinRate 为批次钉住指定汇率，之后重试与补行都复用它。
func (n *ImportExportAmountNormalizer) PinRate(batchID, rateID string) (ImportBatch, error) {
	return ImportBatch{}, ErrNotImplemented
}

// PinnedRate 返回批次已钉住的汇率。
func (n *ImportExportAmountNormalizer) PinnedRate(batchID string) (RateSpec, bool) {
	return RateSpec{}, false
}

// BuildPlan 生成第一版分摊计划。
func (n *ImportExportAmountNormalizer) BuildPlan(batchID string) (AllocationPlan, error) {
	return AllocationPlan{}, ErrNotImplemented
}

// Plan 返回当前分摊计划。
func (n *ImportExportAmountNormalizer) Plan(batchID string) (AllocationPlan, bool) {
	return AllocationPlan{}, false
}

// ConvertLine 读取某行绑定的目标金额。
func (n *ImportExportAmountNormalizer) ConvertLine(batchID, lineID string) (PlanLine, error) {
	return PlanLine{}, ErrNotImplemented
}

// PostLine 按绑定金额落账一行。
func (n *ImportExportAmountNormalizer) PostLine(batchID, lineID string) (PlanLine, error) {
	return PlanLine{}, ErrNotImplemented
}

// FailLine 把一行置为失败并保留原因与金额。
func (n *ImportExportAmountNormalizer) FailLine(batchID, lineID, reason string) (PlanLine, error) {
	return PlanLine{}, ErrNotImplemented
}

// RetryLine 用原预留份额重试失败行。
func (n *ImportExportAmountNormalizer) RetryLine(batchID, lineID string) (PlanLine, error) {
	return PlanLine{}, ErrNotImplemented
}

// Expand 为新增行生成新计划版本。
func (n *ImportExportAmountNormalizer) Expand(batchID string, lines []ImportLine) (AllocationPlan, error) {
	return AllocationPlan{}, ErrNotImplemented
}

// Summary 返回计划汇总。
func (n *ImportExportAmountNormalizer) Summary(batchID string) (PlanSummary, error) {
	return PlanSummary{}, ErrNotImplemented
}

// UpdateRate 更新汇率源，只影响之后创建的批次。
func (n *ImportExportAmountNormalizer) UpdateRate(rateID string, rate RateSpec) error {
	return ErrNotImplemented
}

// Replay 按已钉住汇率重放分摊计划。
func (n *ImportExportAmountNormalizer) Replay(batchID string) (AllocationPlan, error) {
	return AllocationPlan{}, ErrNotImplemented
}

// Commit 提交批次。
func (n *ImportExportAmountNormalizer) Commit(batchID string) (ImportBatch, error) {
	return ImportBatch{}, ErrNotImplemented
}

// Snapshot 导出批次与计划。
func (n *ImportExportAmountNormalizer) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore 从导出内容恢复。
func (n *ImportExportAmountNormalizer) Restore(data []byte) error {
	return ErrNotImplemented
}
