package task

import "errors"

// 套餐变更与账期结算对外返回的业务错误。
var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrInvalidPlan     = errors.New("invalid plan")
	ErrPlanExists      = errors.New("plan already registered")
	ErrPlanLimit       = errors.New("plan limit reached")
	ErrPlanNotFound    = errors.New("plan not found")
	ErrInvalidTenant   = errors.New("invalid tenant")
	ErrInvalidCycle    = errors.New("invalid billing cycle")
	ErrAccountExists   = errors.New("account already open")
	ErrAccountNotFound = errors.New("account not found")
	ErrInvalidPolicy   = errors.New("invalid overage policy")
	ErrPolicyRequired  = errors.New("overage policy required")
	ErrInvalidUnits    = errors.New("invalid usage units")
	ErrUsageBlocked    = errors.New("usage blocked by quota")
	ErrInvalidChange   = errors.New("invalid change request")
	ErrChangeConflict  = errors.New("change id conflict")
	ErrChangeNotFound  = errors.New("change not found")
	ErrCycleClosed     = errors.New("billing cycle closed")
	ErrCycleSettled    = errors.New("billing cycle already settled")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

// OveragePolicy 是降档后超额用量的处置方式。
type OveragePolicy string

const (
	OverageBlock OveragePolicy = "block"
	OverageBill  OveragePolicy = "bill"
)

// 超额记录在账期结算前的业务状态。
const (
	OverageStatusBlocked = "blocked"
	OverageStatusBilled  = "billed"
)

// ChangeState 是套餐变更单状态。
type ChangeState string

const (
	ChangeApplied ChangeState = "applied"
)

// Plan 是套餐定义。
type Plan struct {
	Code          string
	IncludedUnits int
	PriceCents    int64
	OverageCents  int64
}

// Account 是租户账期账户。
type Account struct {
	TenantID   string
	PlanCode   string
	CycleStart int64
	CycleEnd   int64
	UsageUnits int
}

// ChangeRequest 是一次套餐变更的输入。
type ChangeRequest struct {
	ChangeID   string
	TenantID   string
	TargetPlan string
	At         int64
}

// ChangeReceipt 是变更生效后的回执。
type ChangeReceipt struct {
	ChangeID      string
	TenantID      string
	FromPlan      string
	ToPlan        string
	State         ChangeState
	DeltaCents    int64
	OverageUnits  int
	OverageStatus string
	AppliedAt     int64
}

// UsageSnapshot 是租户当前用量视图。
type UsageSnapshot struct {
	TenantID string
	PlanCode string
	Units    int
	Limit    int
	Blocked  bool
}

// OverageRecord 是降档超额记录。
type OverageRecord struct {
	TenantID    string
	ChangeID    string
	Units       int
	AmountCents int64
	Status      string
	Settled     bool
}

// Settlement 是一次账期结算结果。
type Settlement struct {
	TenantID     string
	At           int64
	DeltaCents   int64
	OverageCents int64
	Entries      int
}

// LedgerEntry 是账期上的一条记录。
type LedgerEntry struct {
	TenantID    string
	ChangeID    string
	Kind        string
	AmountCents int64
}

// ResizeConfig 保存套餐数量等上限。
type ResizeConfig struct {
	MaxPlans int
}

// TenantPlanResize 维护套餐、账期账户与变更回执。
type TenantPlanResize struct {
	cfg      ResizeConfig
	plans    map[string]*Plan
	accounts map[string]*Account
	policies map[string]OveragePolicy
	changes  map[string]*ChangeReceipt
	overages map[string][]*OverageRecord
	ledger   map[string][]LedgerEntry
	settled  map[string]bool
}

// NewTenantPlanResize 按给定配置创建套餐变更服务。
func NewTenantPlanResize(cfg ResizeConfig) *TenantPlanResize {
	return &TenantPlanResize{cfg: cfg}
}

// Config 返回配置。
func (r *TenantPlanResize) Config() ResizeConfig {
	return ResizeConfig{}
}

// RegisterPlan 注册一个套餐。
func (r *TenantPlanResize) RegisterPlan(plan Plan) error {
	return ErrNotImplemented
}

// OpenAccount 为租户开通账期账户。
func (r *TenantPlanResize) OpenAccount(tenantID, planCode string, cycleStart, cycleEnd int64) (Account, error) {
	return Account{}, ErrNotImplemented
}

// SelectOveragePolicy 选择租户的超额处置策略。
func (r *TenantPlanResize) SelectOveragePolicy(tenantID string, policy OveragePolicy) error {
	return ErrNotImplemented
}

// Policy 返回租户已选择的超额策略。
func (r *TenantPlanResize) Policy(tenantID string) (OveragePolicy, bool) {
	return "", false
}

// CurrentPlan 返回租户当前套餐。
func (r *TenantPlanResize) CurrentPlan(tenantID string) (Plan, bool) {
	return Plan{}, false
}

// Usage 返回租户当前用量。
func (r *TenantPlanResize) Usage(tenantID string) (UsageSnapshot, bool) {
	return UsageSnapshot{}, false
}

// RecordUsage 累计租户用量。
func (r *TenantPlanResize) RecordUsage(tenantID string, units int) (UsageSnapshot, error) {
	return UsageSnapshot{}, ErrNotImplemented
}

// SubmitChange 提交并立即生效一次套餐变更。
func (r *TenantPlanResize) SubmitChange(req ChangeRequest) (ChangeReceipt, error) {
	return ChangeReceipt{}, ErrNotImplemented
}

// ConfirmChange 返回已生效变更的回执。
func (r *TenantPlanResize) ConfirmChange(changeID string) (ChangeReceipt, error) {
	return ChangeReceipt{}, ErrNotImplemented
}

// PreviewDelta 试算变更差额，不改变任何状态。
func (r *TenantPlanResize) PreviewDelta(tenantID, targetPlan string, at int64) (ChangeReceipt, error) {
	return ChangeReceipt{}, ErrNotImplemented
}

// OverageRecords 返回租户的超额记录。
func (r *TenantPlanResize) OverageRecords(tenantID string) []OverageRecord {
	return nil
}

// SettleCycle 结算账期。
func (r *TenantPlanResize) SettleCycle(tenantID string, at int64) (Settlement, error) {
	return Settlement{}, ErrNotImplemented
}

// ChangeState 按编号查询变更回执。
func (r *TenantPlanResize) ChangeState(changeID string) (ChangeReceipt, bool) {
	return ChangeReceipt{}, false
}

// Ledger 返回租户账期记录。
func (r *TenantPlanResize) Ledger(tenantID string) []LedgerEntry {
	return nil
}

// Snapshot 导出套餐、账户与账目。
func (r *TenantPlanResize) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore 从导出内容恢复。
func (r *TenantPlanResize) Restore(data []byte) error {
	return ErrNotImplemented
}
