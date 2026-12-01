package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// 多步表单对外返回的业务错误。
var (
	ErrNotImplemented    = errors.New("not implemented")
	ErrInvalidForm       = errors.New("invalid form id")
	ErrNoSteps           = errors.New("no steps declared")
	ErrStepLimit         = errors.New("step limit reached")
	ErrDuplicateStep     = errors.New("duplicate step")
	ErrDraftExists       = errors.New("filling draft already exists")
	ErrStateConflict     = errors.New("form state conflict")
	ErrStepNotFound      = errors.New("step not found")
	ErrAnswerTooLarge    = errors.New("answer exceeds size limit")
	ErrSnapshotImmutable = errors.New("submitted snapshot is immutable")
	ErrReasonRequired    = errors.New("reason required")
	ErrSnapshotLimit     = errors.New("snapshot limit reached")
	ErrBadSnapshot       = errors.New("bad snapshot")
)

// FormStatus 是表单当前所处阶段。
type FormStatus string

const (
	FormFilling   FormStatus = "filling"
	FormSubmitted FormStatus = "submitted"
	FormReturned  FormStatus = "returned"
	FormApproved  FormStatus = "approved"
	FormRejected  FormStatus = "rejected"
)

// WizardConfig 保存步骤、答案与快照的数量上限。
type WizardConfig struct {
	MaxSteps       int
	MaxAnswerBytes int
	MaxSnapshots   int
}

// StepAnswer 是某个步骤在草稿里的答案。
type StepAnswer struct {
	StepID  string
	Version int
	Content string
	Valid   bool
}

// FormDraft 是当前填写中的草稿。
type FormDraft struct {
	FormID   string
	Revision int
	Status   FormStatus
	Steps    []StepAnswer
}

// FormSnapshot 是提交时冻结的整份答案。
type FormSnapshot struct {
	FormID   string
	Revision int
	FrozenAt int64
	Steps    []StepAnswer
}

// FormRecord 是表单状态记录。
type FormRecord struct {
	FormID   string
	Status   FormStatus
	Revision int
	Reason   string
}

// MissingStepsError 列出提交时缺失或未通过的步骤。
type MissingStepsError struct {
	Steps []string
}

// Error 实现错误接口。
func (e *MissingStepsError) Error() string {
	return fmt.Sprintf("missing steps: %s", strings.Join(e.Steps, ","))
}

// CollabFormWizard 维护草稿、提交快照与退回修订。
type CollabFormWizard struct {
	mu        sync.RWMutex
	cfg       WizardConfig
	drafts    map[string]*FormDraft
	snapshots map[string][]FormSnapshot
	records   map[string]*FormRecord
}

// NewCollabFormWizard 按给定配置创建表单服务。
func NewCollabFormWizard(cfg WizardConfig) *CollabFormWizard {
	return &CollabFormWizard{
		cfg:       cfg,
		drafts:    make(map[string]*FormDraft),
		snapshots: make(map[string][]FormSnapshot),
		records:   make(map[string]*FormRecord),
	}
}

// Config 返回配置。
func (w *CollabFormWizard) Config() WizardConfig {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.cfg
}

// StartDraft 为表单创建第一份填写中草稿。
func (w *CollabFormWizard) StartDraft(formID string, stepIDs []string) (FormDraft, error) {
	if strings.TrimSpace(formID) == "" {
		return FormDraft{}, ErrInvalidForm
	}
	if len(stepIDs) == 0 {
		return FormDraft{}, ErrNoSteps
	}
	seen := make(map[string]struct{}, len(stepIDs))
	for _, stepID := range stepIDs {
		if _, ok := seen[stepID]; ok {
			return FormDraft{}, ErrDuplicateStep
		}
		seen[stepID] = struct{}{}
	}
	if w.cfg.MaxSteps > 0 && len(stepIDs) > w.cfg.MaxSteps {
		return FormDraft{}, ErrStepLimit
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if existing, ok := w.drafts[formID]; ok {
		if isEditable(existing.Status) {
			return FormDraft{}, ErrDraftExists
		}
		return FormDraft{}, ErrStateConflict
	}

	steps := make([]StepAnswer, len(stepIDs))
	for i, stepID := range stepIDs {
		steps[i] = StepAnswer{StepID: stepID}
	}
	draft := &FormDraft{
		FormID:   formID,
		Revision: 1,
		Status:   FormFilling,
		Steps:    steps,
	}
	w.drafts[formID] = draft
	w.records[formID] = &FormRecord{FormID: formID, Status: FormFilling, Revision: 1}
	return cloneDraft(draft), nil
}

// SaveStep 保存某一步骤的答案。
func (w *CollabFormWizard) SaveStep(formID, stepID, content string) (FormDraft, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	draft, ok := w.drafts[formID]
	if !ok {
		return FormDraft{}, ErrStateConflict
	}
	if !isEditable(draft.Status) {
		return FormDraft{}, ErrSnapshotImmutable
	}
	idx := indexOfStep(draft.Steps, stepID)
	if idx < 0 {
		return FormDraft{}, ErrStepNotFound
	}
	if w.cfg.MaxAnswerBytes > 0 && len(content) > w.cfg.MaxAnswerBytes {
		return FormDraft{}, ErrAnswerTooLarge
	}

	draft.Steps[idx].Content = content
	draft.Steps[idx].Version++
	draft.Steps[idx].Valid = false
	return cloneDraft(draft), nil
}

// ValidateStep 记录某一步骤的校验结论。
func (w *CollabFormWizard) ValidateStep(formID, stepID string, valid bool) (FormDraft, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	draft, ok := w.drafts[formID]
	if !ok {
		return FormDraft{}, ErrStateConflict
	}
	if !isEditable(draft.Status) {
		return FormDraft{}, ErrSnapshotImmutable
	}
	idx := indexOfStep(draft.Steps, stepID)
	if idx < 0 {
		return FormDraft{}, ErrStepNotFound
	}

	draft.Steps[idx].Valid = valid
	draft.Steps[idx].Version++
	return cloneDraft(draft), nil
}

// Submit 校验前置步骤并冻结整份答案快照。
func (w *CollabFormWizard) Submit(formID string, at int64) (FormSnapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	draft, ok := w.drafts[formID]
	if !ok || !isEditable(draft.Status) {
		return FormSnapshot{}, ErrStateConflict
	}

	missing := make([]string, 0)
	for _, step := range draft.Steps {
		if step.Version == 0 || !step.Valid {
			missing = append(missing, step.StepID)
		}
	}
	if len(missing) > 0 {
		return FormSnapshot{}, &MissingStepsError{Steps: missing}
	}
	if w.cfg.MaxSnapshots > 0 && len(w.snapshots[formID]) >= w.cfg.MaxSnapshots {
		return FormSnapshot{}, ErrSnapshotLimit
	}

	snapshot := FormSnapshot{
		FormID:   formID,
		Revision: draft.Revision,
		FrozenAt: at,
		Steps:    cloneSteps(draft.Steps),
	}
	w.snapshots[formID] = append(w.snapshots[formID], snapshot)
	draft.Status = FormSubmitted
	w.records[formID] = &FormRecord{
		FormID:   formID,
		Status:   FormSubmitted,
		Revision: draft.Revision,
	}
	return cloneSnapshot(snapshot), nil
}

// ReturnForRevision 基于最近快照新建修订草稿。
func (w *CollabFormWizard) ReturnForRevision(formID, reason string) (FormDraft, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	draft, ok := w.drafts[formID]
	if !ok || draft.Status != FormSubmitted {
		return FormDraft{}, ErrStateConflict
	}
	history := w.snapshots[formID]
	if len(history) == 0 {
		return FormDraft{}, ErrStateConflict
	}

	latest := history[len(history)-1]
	revision := latest.Revision + 1
	revised := &FormDraft{
		FormID:   formID,
		Revision: revision,
		Status:   FormReturned,
		Steps:    cloneSteps(latest.Steps),
	}
	w.drafts[formID] = revised
	w.records[formID] = &FormRecord{
		FormID:   formID,
		Status:   FormReturned,
		Revision: revision,
		Reason:   reason,
	}
	return cloneDraft(revised), nil
}

// Approve 通过一份已提交表单。
func (w *CollabFormWizard) Approve(formID string) (FormRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	draft, ok := w.drafts[formID]
	if !ok || draft.Status != FormSubmitted {
		return FormRecord{}, ErrStateConflict
	}

	draft.Status = FormApproved
	record := &FormRecord{FormID: formID, Status: FormApproved, Revision: draft.Revision}
	w.records[formID] = record
	return *record, nil
}

// Reject 驳回一份已提交表单。
func (w *CollabFormWizard) Reject(formID, reason string) (FormRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	draft, ok := w.drafts[formID]
	if !ok || draft.Status != FormSubmitted {
		return FormRecord{}, ErrStateConflict
	}
	if strings.TrimSpace(reason) == "" {
		return FormRecord{}, ErrReasonRequired
	}

	draft.Status = FormRejected
	record := &FormRecord{
		FormID:   formID,
		Status:   FormRejected,
		Revision: draft.Revision,
		Reason:   reason,
	}
	w.records[formID] = record
	return *record, nil
}

// CurrentDraft 返回表单当前草稿。
func (w *CollabFormWizard) CurrentDraft(formID string) (FormDraft, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	draft, ok := w.drafts[formID]
	if !ok {
		return FormDraft{}, false
	}
	return cloneDraft(draft), true
}

// LatestSnapshot 返回最近一份提交快照。
func (w *CollabFormWizard) LatestSnapshot(formID string) (FormSnapshot, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	history := w.snapshots[formID]
	if len(history) == 0 {
		return FormSnapshot{}, false
	}
	return cloneSnapshot(history[len(history)-1]), true
}

// SnapshotHistory 返回表单的全部提交快照。
func (w *CollabFormWizard) SnapshotHistory(formID string) []FormSnapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()

	history := w.snapshots[formID]
	if len(history) == 0 {
		return nil
	}
	out := make([]FormSnapshot, len(history))
	for i, snapshot := range history {
		out[i] = cloneSnapshot(snapshot)
	}
	return out
}

// Record 返回表单状态记录。
func (w *CollabFormWizard) Record(formID string) (FormRecord, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	record, ok := w.records[formID]
	if !ok {
		return FormRecord{}, false
	}
	return *record, true
}

// wizardPayload 是导出/载入使用的序列化结构。
type wizardPayload struct {
	Drafts    map[string]*FormDraft     `json:"drafts"`
	Snapshots map[string][]FormSnapshot `json:"snapshots"`
	Records   map[string]*FormRecord    `json:"records"`
}

// Export 导出草稿、快照与状态。
func (w *CollabFormWizard) Export() ([]byte, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	payload := wizardPayload{
		Drafts:    make(map[string]*FormDraft, len(w.drafts)),
		Snapshots: make(map[string][]FormSnapshot, len(w.snapshots)),
		Records:   make(map[string]*FormRecord, len(w.records)),
	}
	for formID, draft := range w.drafts {
		copied := cloneDraft(draft)
		payload.Drafts[formID] = &copied
	}
	for formID, history := range w.snapshots {
		copied := make([]FormSnapshot, len(history))
		for i, snapshot := range history {
			copied[i] = cloneSnapshot(snapshot)
		}
		payload.Snapshots[formID] = copied
	}
	for formID, record := range w.records {
		copied := *record
		payload.Records[formID] = &copied
	}
	return json.Marshal(payload)
}

// Load 从导出内容恢复。
func (w *CollabFormWizard) Load(data []byte) error {
	var payload wizardPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	drafts := payload.Drafts
	if drafts == nil {
		drafts = make(map[string]*FormDraft)
	}
	snapshots := payload.Snapshots
	if snapshots == nil {
		snapshots = make(map[string][]FormSnapshot)
	}
	records := payload.Records
	if records == nil {
		records = make(map[string]*FormRecord)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.drafts = drafts
	w.snapshots = snapshots
	w.records = records
	return nil
}

// isEditable 判断草稿当前是否允许写入：填写中与退回修订可编辑。
func isEditable(status FormStatus) bool {
	return status == FormFilling || status == FormReturned
}

// indexOfStep 按步骤标识查找下标，未知步骤返回 -1。
func indexOfStep(steps []StepAnswer, stepID string) int {
	for i, step := range steps {
		if step.StepID == stepID {
			return i
		}
	}
	return -1
}

// cloneSteps 深拷贝步骤答案，隔离调用方与内部切片。
func cloneSteps(steps []StepAnswer) []StepAnswer {
	if len(steps) == 0 {
		return nil
	}
	out := make([]StepAnswer, len(steps))
	copy(out, steps)
	return out
}

// cloneDraft 返回草稿的值拷贝。
func cloneDraft(draft *FormDraft) FormDraft {
	return FormDraft{
		FormID:   draft.FormID,
		Revision: draft.Revision,
		Status:   draft.Status,
		Steps:    cloneSteps(draft.Steps),
	}
}

// cloneSnapshot 返回快照的值拷贝。
func cloneSnapshot(snapshot FormSnapshot) FormSnapshot {
	return FormSnapshot{
		FormID:   snapshot.FormID,
		Revision: snapshot.Revision,
		FrozenAt: snapshot.FrozenAt,
		Steps:    cloneSteps(snapshot.Steps),
	}
}
