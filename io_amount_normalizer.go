package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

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

// snapshotVersion 是导出载荷的格式版本。
const snapshotVersion = 1

// defaultMaxLines 在配置未给出正上限时使用的单批行数硬上限。
const defaultMaxLines = 1000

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

// storedLine 是单行的服务端权威状态：金额一旦在计划版本中绑定便不再变化。
type storedLine struct {
	LineID       string    `json:"line_id"`
	SourceAmount int64     `json:"source_amount"`
	TargetAmount int64     `json:"target_amount"`
	State        LineState `json:"state"`
	FailReason   string    `json:"fail_reason"`
}

// batchRecord 保存一个批次的完整持久化状态。
type batchRecord struct {
	View       ImportBatch
	Pinned     RateSpec
	HasPinned  bool
	HasPlan    bool
	PlanRateID string
	PlanRound  string
	// Blocks 记录每次分摊生成对应的行标识块：首版为全部初始行，
	// 每次扩容追加一个新行块。重放按块复用钉住汇率，绝不跨块重分摊。
	Blocks [][]string
	Lines  []*storedLine
}

// snapshotEnvelope 是 Snapshot/Restore 的导出载荷。
type snapshotEnvelope struct {
	Version int                 `json:"version"`
	Config  NormalizerConfig    `json:"config"`
	Rates   map[string]RateSpec `json:"rates"`
	Batches []snapshotBatch     `json:"batches"`
}

type snapshotBatch struct {
	View       ImportBatch  `json:"view"`
	Pinned     RateSpec     `json:"pinned"`
	HasPinned  bool         `json:"has_pinned"`
	HasPlan    bool         `json:"has_plan"`
	PlanRateID string       `json:"plan_rate_id"`
	PlanRound  string       `json:"plan_rounding"`
	Blocks     [][]string   `json:"blocks"`
	Lines      []storedLine `json:"lines"`
}

// ImportExportAmountNormalizer 维护批次、汇率与分摊计划。
type ImportExportAmountNormalizer struct {
	cfg     NormalizerConfig
	batches map[string]*ImportBatch
	rates   map[string]RateSpec
	plans   map[string]*AllocationPlan
	records map[string]*batchRecord
}

// NewImportExportAmountNormalizer 按给定配置创建导入服务。
func NewImportExportAmountNormalizer(cfg NormalizerConfig) *ImportExportAmountNormalizer {
	return &ImportExportAmountNormalizer{
		cfg:     cfg,
		batches: make(map[string]*ImportBatch),
		rates:   make(map[string]RateSpec),
		plans:   make(map[string]*AllocationPlan),
		records: make(map[string]*batchRecord),
	}
}

// Config 返回配置。
func (n *ImportExportAmountNormalizer) Config() NormalizerConfig {
	return n.cfg
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validRoundingMode(mode string) bool {
	return mode == RoundingHalfUp || mode == RoundingFloor
}

// validateRateSpec 按登记规则校验汇率：标识、分子分母与舍入模式。
func validateRateSpec(rate RateSpec) error {
	if isBlankIdentifier(rate.ID) || rate.Numerator <= 0 || rate.Denominator <= 0 {
		return ErrInvalidRate
	}
	if !validRoundingMode(rate.Rounding) {
		return ErrInvalidRounding
	}
	return nil
}

func (n *ImportExportAmountNormalizer) effectiveMaxLines() int {
	if n.cfg.MaxLines > 0 {
		return n.cfg.MaxLines
	}
	return defaultMaxLines
}

func (rec *batchRecord) findLine(lineID string) *storedLine {
	for _, line := range rec.Lines {
		if line.LineID == lineID {
			return line
		}
	}
	return nil
}

func toPlanLine(line *storedLine) PlanLine {
	return PlanLine{
		LineID:       line.LineID,
		SourceAmount: line.SourceAmount,
		TargetAmount: line.TargetAmount,
		State:        line.State,
		FailReason:   line.FailReason,
	}
}

// buildPlanView 由权威行状态构造计划视图；总额恒等于行金额之和。
func (n *ImportExportAmountNormalizer) buildPlanView(rec *batchRecord) AllocationPlan {
	lines := make([]PlanLine, 0, len(rec.Lines))
	var total int64
	for _, line := range rec.Lines {
		lines = append(lines, toPlanLine(line))
		total += line.TargetAmount
	}
	return AllocationPlan{
		BatchID:     rec.View.BatchID,
		Version:     rec.View.PlanVersion,
		RateID:      rec.PlanRateID,
		Rounding:    rec.PlanRound,
		Lines:       lines,
		TotalTarget: total,
	}
}

func (n *ImportExportAmountNormalizer) requireRecord(batchID string) (*batchRecord, error) {
	rec := n.records[batchID]
	if rec == nil {
		return nil, ErrBatchNotFound
	}
	return rec, nil
}

// allocateBlock 为一个分摊块绑定目标金额。
//
// 每行先按汇率换算并向下取整到目标最小单位；块内汇总按钉住的舍入模式取整；
// 汇总取整与逐行取整之和的差额整笔加到块内按行标识升序的首行。
func allocateBlock(lines []*storedLine, rate RateSpec) map[string]int64 {
	targets := make(map[string]int64, len(lines))
	ids := make([]string, 0, len(lines))
	var floorSum int64
	var sourceSum int64
	for _, line := range lines {
		floored := line.SourceAmount * rate.Numerator / rate.Denominator
		targets[line.LineID] = floored
		floorSum += floored
		sourceSum += line.SourceAmount
		ids = append(ids, line.LineID)
	}

	convertedTotal := sourceSum * rate.Numerator
	var roundedTotal int64
	if rate.Rounding == RoundingFloor {
		roundedTotal = convertedTotal / rate.Denominator
	} else {
		// half_up：对非负有理数 p/q 等价于 floor((2p+q)/(2q))。
		roundedTotal = (2*convertedTotal + rate.Denominator) / (2 * rate.Denominator)
	}

	remainder := roundedTotal - floorSum
	sort.Strings(ids)
	if remainder > 0 && len(ids) > 0 {
		targets[ids[0]] += remainder
	}
	return targets
}

// CreateBatch 接受一批导入行。
func (n *ImportExportAmountNormalizer) CreateBatch(batchID string, lines []ImportLine) (ImportBatch, error) {
	if isBlankIdentifier(batchID) {
		return ImportBatch{}, ErrInvalidBatchID
	}
	if len(lines) == 0 {
		return ImportBatch{}, ErrEmptyBatch
	}

	seenLineIDs := make(map[string]struct{}, len(lines))
	stored := make([]*storedLine, 0, len(lines))
	for _, input := range lines {
		if isBlankIdentifier(input.LineID) {
			return ImportBatch{}, ErrInvalidLineID
		}
		if _, duplicated := seenLineIDs[input.LineID]; duplicated {
			return ImportBatch{}, ErrDuplicateLine
		}
		seenLineIDs[input.LineID] = struct{}{}
		if input.SourceAmount < 0 {
			return ImportBatch{}, ErrInvalidAmount
		}
		stored = append(stored, &storedLine{
			LineID:       input.LineID,
			SourceAmount: input.SourceAmount,
			State:        LinePending,
		})
	}

	if len(lines) > n.effectiveMaxLines() {
		return ImportBatch{}, ErrLineLimit
	}
	if _, exists := n.records[batchID]; exists {
		return ImportBatch{}, ErrBatchExists
	}

	rec := &batchRecord{
		View: ImportBatch{
			BatchID:     batchID,
			State:       BatchReceived,
			RateID:      "",
			PlanVersion: 0,
			LineCount:   len(lines),
		},
		Lines: stored,
	}
	n.records[batchID] = rec
	n.batches[batchID] = &rec.View
	return rec.View, nil
}

// BatchState 返回批次视图。
func (n *ImportExportAmountNormalizer) BatchState(batchID string) (ImportBatch, bool) {
	rec := n.records[batchID]
	if rec == nil {
		return ImportBatch{}, false
	}
	return rec.View, true
}

// RegisterRate 登记一个可被批次钉住的汇率版本。
func (n *ImportExportAmountNormalizer) RegisterRate(rate RateSpec) error {
	if err := validateRateSpec(rate); err != nil {
		return err
	}
	if _, exists := n.rates[rate.ID]; exists {
		return ErrRateExists
	}
	n.rates[rate.ID] = rate
	return nil
}

// PinRate 为批次钉住指定汇率，之后重试与补行都复用它。
func (n *ImportExportAmountNormalizer) PinRate(batchID, rateID string) (ImportBatch, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return ImportBatch{}, err
	}
	if rec.View.State == BatchCommitted {
		return ImportBatch{}, ErrBatchCommitted
	}

	if rec.HasPinned {
		if rec.View.RateID == rateID {
			// 重复钉住同一汇率：幂等，且不覆盖批次开始时固定的汇率快照。
			return rec.View, nil
		}
		return ImportBatch{}, ErrRatePinned
	}

	rate, ok := n.rates[rateID]
	if !ok {
		return ImportBatch{}, ErrRateNotFound
	}

	// 复制汇率规格作为批次私有快照；之后 UpdateRate 不再影响本批次。
	rec.Pinned = rate
	rec.HasPinned = true
	rec.View.RateID = rate.ID
	rec.View.State = BatchRatePinned
	return rec.View, nil
}

// PinnedRate 返回批次已钉住的汇率（批次私有快照）。
func (n *ImportExportAmountNormalizer) PinnedRate(batchID string) (RateSpec, bool) {
	rec := n.records[batchID]
	if rec == nil || !rec.HasPinned {
		return RateSpec{}, false
	}
	return rec.Pinned, true
}

// BuildPlan 生成第一版分摊计划。
func (n *ImportExportAmountNormalizer) BuildPlan(batchID string) (AllocationPlan, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return AllocationPlan{}, err
	}
	if rec.View.State == BatchCommitted {
		return AllocationPlan{}, ErrBatchCommitted
	}
	if !rec.HasPinned {
		return AllocationPlan{}, ErrRateNotPinned
	}
	if rec.HasPlan {
		// 首版计划已生成：重复构建不重算、不回收版本、不改动绑定与状态。
		return n.buildPlanView(rec), nil
	}

	targets := allocateBlock(rec.Lines, rec.Pinned)
	blockIDs := make([]string, 0, len(rec.Lines))
	for _, line := range rec.Lines {
		line.TargetAmount = targets[line.LineID]
		line.State = LineAllocated
		line.FailReason = ""
		blockIDs = append(blockIDs, line.LineID)
	}

	rec.Blocks = [][]string{blockIDs}
	rec.HasPlan = true
	rec.PlanRateID = rec.Pinned.ID
	rec.PlanRound = rec.Pinned.Rounding
	rec.View.PlanVersion = 1
	rec.View.State = BatchPlanned
	return n.buildPlanView(rec), nil
}

// Plan 返回当前分摊计划。
func (n *ImportExportAmountNormalizer) Plan(batchID string) (AllocationPlan, bool) {
	rec := n.records[batchID]
	if rec == nil || !rec.HasPlan {
		return AllocationPlan{}, false
	}
	return n.buildPlanView(rec), true
}

// ConvertLine 读取某行绑定的目标金额（只读，不改状态）。
func (n *ImportExportAmountNormalizer) ConvertLine(batchID, lineID string) (PlanLine, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return PlanLine{}, err
	}
	if !rec.HasPlan {
		return PlanLine{}, ErrPlanNotReady
	}
	line := rec.findLine(lineID)
	if line == nil {
		return PlanLine{}, ErrLineNotFound
	}
	return toPlanLine(line), nil
}

// requirePlanLine 取出计划中的行；计划未生成或行未知时返回对应错误。
func (n *ImportExportAmountNormalizer) requirePlanLine(batchID, lineID string) (*batchRecord, *storedLine, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return nil, nil, err
	}
	if !rec.HasPlan {
		return rec, nil, ErrPlanNotReady
	}
	line := rec.findLine(lineID)
	if line == nil {
		return rec, nil, ErrLineNotFound
	}
	return rec, line, nil
}

// PostLine 按绑定金额落账一行。
func (n *ImportExportAmountNormalizer) PostLine(batchID, lineID string) (PlanLine, error) {
	_, line, err := n.requirePlanLine(batchID, lineID)
	if err != nil {
		return PlanLine{}, err
	}
	switch line.State {
	case LinePosted:
		return PlanLine{}, ErrLinePosted
	case LineFailed:
		// 失败行必须先走 RetryLine 使用原份额重试。
		return PlanLine{}, ErrLineFailed
	}
	line.State = LinePosted
	return toPlanLine(line), nil
}

// FailLine 把一行置为失败并保留原因与已绑定金额。
func (n *ImportExportAmountNormalizer) FailLine(batchID, lineID, reason string) (PlanLine, error) {
	_, line, err := n.requirePlanLine(batchID, lineID)
	if err != nil {
		return PlanLine{}, err
	}
	if line.State == LinePosted {
		return PlanLine{}, ErrLinePosted
	}
	line.State = LineFailed
	line.FailReason = reason
	return toPlanLine(line), nil
}

// RetryLine 用原预留份额重试失败行：不重新换算，也不重新分摊其他行。
func (n *ImportExportAmountNormalizer) RetryLine(batchID, lineID string) (PlanLine, error) {
	_, line, err := n.requirePlanLine(batchID, lineID)
	if err != nil {
		return PlanLine{}, err
	}
	if line.State == LinePosted {
		return PlanLine{}, ErrLinePosted
	}
	// 失败行或已绑定待落账行都直接按原绑定份额完成落账。
	line.State = LinePosted
	return toPlanLine(line), nil
}

// Expand 为新增行生成新计划版本：旧行金额、状态与绑定关系保持不变。
func (n *ImportExportAmountNormalizer) Expand(batchID string, lines []ImportLine) (AllocationPlan, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return AllocationPlan{}, err
	}
	if rec.View.State == BatchCommitted {
		return AllocationPlan{}, ErrBatchCommitted
	}
	if len(lines) == 0 {
		return AllocationPlan{}, ErrEmptyBatch
	}

	existingIDs := make(map[string]struct{}, len(rec.Lines))
	for _, line := range rec.Lines {
		existingIDs[line.LineID] = struct{}{}
	}
	newIDs := make(map[string]struct{}, len(lines))
	newLines := make([]*storedLine, 0, len(lines))
	blockIDs := make([]string, 0, len(lines))
	for _, input := range lines {
		if isBlankIdentifier(input.LineID) {
			return AllocationPlan{}, ErrInvalidLineID
		}
		if _, exists := existingIDs[input.LineID]; exists {
			return AllocationPlan{}, ErrDuplicateLine
		}
		if _, duplicated := newIDs[input.LineID]; duplicated {
			return AllocationPlan{}, ErrDuplicateLine
		}
		newIDs[input.LineID] = struct{}{}
		if input.SourceAmount < 0 {
			return AllocationPlan{}, ErrInvalidAmount
		}
		newLines = append(newLines, &storedLine{
			LineID:       input.LineID,
			SourceAmount: input.SourceAmount,
			State:        LineAllocated,
		})
		blockIDs = append(blockIDs, input.LineID)
	}

	if len(rec.Lines)+len(newLines) > n.effectiveMaxLines() {
		return AllocationPlan{}, ErrLineLimit
	}
	if !rec.HasPlan {
		return AllocationPlan{}, ErrPlanNotReady
	}

	// 仅对新增行块做一次钉住汇率分摊；旧行绑定原样保留。
	targets := allocateBlock(newLines, rec.Pinned)
	for _, line := range newLines {
		line.TargetAmount = targets[line.LineID]
	}

	rec.Lines = append(rec.Lines, newLines...)
	rec.Blocks = append(rec.Blocks, blockIDs)
	rec.View.LineCount = len(rec.Lines)
	rec.View.PlanVersion += 1
	rec.View.State = BatchPlanned
	rec.HasPlan = true
	rec.PlanRateID = rec.Pinned.ID
	rec.PlanRound = rec.Pinned.Rounding
	return n.buildPlanView(rec), nil
}

// Summary 返回计划汇总；总额与明细之和恒等。
func (n *ImportExportAmountNormalizer) Summary(batchID string) (PlanSummary, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return PlanSummary{}, err
	}
	if !rec.HasPlan {
		return PlanSummary{}, ErrPlanNotReady
	}

	summary := PlanSummary{LineCount: len(rec.Lines)}
	for _, line := range rec.Lines {
		summary.TotalTarget += line.TargetAmount
		summary.LinesTotal += line.TargetAmount
		switch line.State {
		case LinePosted:
			summary.Posted++
		case LineFailed:
			summary.Failed++
		}
	}
	return summary, nil
}

// UpdateRate 更新汇率源，只影响之后钉住的批次；已钉住批次持有私有快照。
func (n *ImportExportAmountNormalizer) UpdateRate(rateID string, rate RateSpec) error {
	if isBlankIdentifier(rateID) || rate.Numerator <= 0 || rate.Denominator <= 0 {
		return ErrInvalidRate
	}
	if !validRoundingMode(rate.Rounding) {
		return ErrInvalidRounding
	}
	if _, exists := n.rates[rateID]; !exists {
		return ErrRateNotFound
	}
	rate.ID = rateID
	n.rates[rateID] = rate
	return nil
}

// Replay 按批次钉住的汇率与舍入模式逐块重放分摊；结果与已绑定金额一致，
// 不依赖汇率源的当前值，也不改变任何行的落账状态。
func (n *ImportExportAmountNormalizer) Replay(batchID string) (AllocationPlan, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return AllocationPlan{}, err
	}
	if !rec.HasPinned {
		return AllocationPlan{}, ErrRateNotPinned
	}
	if !rec.HasPlan {
		return AllocationPlan{}, ErrPlanNotReady
	}

	for _, blockIDs := range rec.Blocks {
		block := make([]*storedLine, 0, len(blockIDs))
		for _, lineID := range blockIDs {
			if line := rec.findLine(lineID); line != nil {
				block = append(block, line)
			}
		}
		targets := allocateBlock(block, rec.Pinned)
		for lineID, amount := range targets {
			if line := rec.findLine(lineID); line != nil {
				line.TargetAmount = amount
			}
		}
	}
	return n.buildPlanView(rec), nil
}

// Commit 提交批次：所有行均已落账后才转为只读的已提交状态。
func (n *ImportExportAmountNormalizer) Commit(batchID string) (ImportBatch, error) {
	rec, err := n.requireRecord(batchID)
	if err != nil {
		return ImportBatch{}, err
	}
	if rec.View.State == BatchCommitted {
		return rec.View, nil
	}
	if !rec.HasPlan {
		return ImportBatch{}, ErrPlanNotReady
	}
	for _, line := range rec.Lines {
		if line.State != LinePosted {
			return ImportBatch{}, ErrUnpostedLines
		}
	}
	rec.View.State = BatchCommitted
	return rec.View, nil
}

// Snapshot 导出全部批次的状态、钉住汇率、计划版本、行金额与落账状态。
func (n *ImportExportAmountNormalizer) Snapshot() ([]byte, error) {
	env := snapshotEnvelope{
		Version: snapshotVersion,
		Config:  n.cfg,
		Rates:   make(map[string]RateSpec, len(n.rates)),
		Batches: make([]snapshotBatch, 0, len(n.records)),
	}
	for rateID, rate := range n.rates {
		env.Rates[rateID] = rate
	}

	batchIDs := make([]string, 0, len(n.records))
	for batchID := range n.records {
		batchIDs = append(batchIDs, batchID)
	}
	sort.Strings(batchIDs)

	for _, batchID := range batchIDs {
		rec := n.records[batchID]
		batch := snapshotBatch{
			View:       rec.View,
			Pinned:     rec.Pinned,
			HasPinned:  rec.HasPinned,
			HasPlan:    rec.HasPlan,
			PlanRateID: rec.PlanRateID,
			PlanRound:  rec.PlanRound,
			Blocks:     rec.Blocks,
			Lines:      make([]storedLine, 0, len(rec.Lines)),
		}
		for _, line := range rec.Lines {
			batch.Lines = append(batch.Lines, *line)
		}
		env.Batches = append(env.Batches, batch)
	}

	return json.Marshal(env)
}

// Restore 从导出内容原子恢复；载荷损坏时返回 ErrBadSnapshot 且现有状态不变。
func (n *ImportExportAmountNormalizer) Restore(data []byte) error {
	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return ErrBadSnapshot
	}
	if env.Version != snapshotVersion || env.Batches == nil {
		return ErrBadSnapshot
	}

	rates := make(map[string]RateSpec, len(env.Rates))
	for rateID, rate := range env.Rates {
		if isBlankIdentifier(rateID) {
			return ErrBadSnapshot
		}
		rates[rateID] = rate
	}

	records := make(map[string]*batchRecord, len(env.Batches))
	for _, batch := range env.Batches {
		if isBlankIdentifier(batch.View.BatchID) || len(batch.Lines) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := records[batch.View.BatchID]; exists {
			return ErrBadSnapshot
		}
		if batch.HasPlan && len(batch.Blocks) == 0 {
			return ErrBadSnapshot
		}

		rec := &batchRecord{
			View:       batch.View,
			Pinned:     batch.Pinned,
			HasPinned:  batch.HasPinned,
			HasPlan:    batch.HasPlan,
			PlanRateID: batch.PlanRateID,
			PlanRound:  batch.PlanRound,
			Blocks:     batch.Blocks,
			Lines:      make([]*storedLine, 0, len(batch.Lines)),
		}
		lineIDs := make(map[string]struct{}, len(batch.Lines))
		for i := range batch.Lines {
			line := batch.Lines[i]
			if isBlankIdentifier(line.LineID) {
				return ErrBadSnapshot
			}
			if _, duplicated := lineIDs[line.LineID]; duplicated {
				return ErrBadSnapshot
			}
			lineIDs[line.LineID] = struct{}{}
			rec.Lines = append(rec.Lines, &line)
		}
		records[rec.View.BatchID] = rec
	}

	// 全部校验通过后才整体替换接收者状态，保证失败恢复不破坏现有批次。
	n.cfg = env.Config
	n.rates = rates
	n.records = records
	n.batches = make(map[string]*ImportBatch, len(records))
	n.plans = make(map[string]*AllocationPlan)
	for batchID, rec := range records {
		n.batches[batchID] = &rec.View
	}
	return nil
}
