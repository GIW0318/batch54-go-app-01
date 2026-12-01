package task

import (
	"errors"
	"fmt"
	"strings"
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
	cfg       WizardConfig
	drafts    map[string]*FormDraft
	snapshots map[string][]FormSnapshot
	records   map[string]*FormRecord
}

// NewCollabFormWizard 按给定配置创建表单服务。
func NewCollabFormWizard(cfg WizardConfig) *CollabFormWizard {
	return &CollabFormWizard{cfg: cfg}
}

// Config 返回配置。
func (w *CollabFormWizard) Config() WizardConfig {
	return WizardConfig{}
}

// StartDraft 为表单创建第一份填写中草稿。
func (w *CollabFormWizard) StartDraft(formID string, stepIDs []string) (FormDraft, error) {
	return FormDraft{}, ErrNotImplemented
}

// SaveStep 保存某一步骤的答案。
func (w *CollabFormWizard) SaveStep(formID, stepID, content string) (FormDraft, error) {
	return FormDraft{}, ErrNotImplemented
}

// ValidateStep 记录某一步骤的校验结论。
func (w *CollabFormWizard) ValidateStep(formID, stepID string, valid bool) (FormDraft, error) {
	return FormDraft{}, ErrNotImplemented
}

// Submit 校验前置步骤并冻结整份答案快照。
func (w *CollabFormWizard) Submit(formID string, at int64) (FormSnapshot, error) {
	return FormSnapshot{}, ErrNotImplemented
}

// ReturnForRevision 基于最近快照新建修订草稿。
func (w *CollabFormWizard) ReturnForRevision(formID, reason string) (FormDraft, error) {
	return FormDraft{}, ErrNotImplemented
}

// Approve 通过一份已提交表单。
func (w *CollabFormWizard) Approve(formID string) (FormRecord, error) {
	return FormRecord{}, ErrNotImplemented
}

// Reject 驳回一份已提交表单。
func (w *CollabFormWizard) Reject(formID, reason string) (FormRecord, error) {
	return FormRecord{}, ErrNotImplemented
}

// CurrentDraft 返回表单当前草稿。
func (w *CollabFormWizard) CurrentDraft(formID string) (FormDraft, bool) {
	return FormDraft{}, false
}

// LatestSnapshot 返回最近一份提交快照。
func (w *CollabFormWizard) LatestSnapshot(formID string) (FormSnapshot, bool) {
	return FormSnapshot{}, false
}

// SnapshotHistory 返回表单的全部提交快照。
func (w *CollabFormWizard) SnapshotHistory(formID string) []FormSnapshot {
	return nil
}

// Record 返回表单状态记录。
func (w *CollabFormWizard) Record(formID string) (FormRecord, bool) {
	return FormRecord{}, false
}

// Export 导出草稿、快照与状态。
func (w *CollabFormWizard) Export() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Load 从导出内容恢复。
func (w *CollabFormWizard) Load(data []byte) error {
	return ErrNotImplemented
}
