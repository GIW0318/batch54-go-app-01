package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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
	mu       sync.Mutex
	cfg      ResizeConfig
	plans    map[string]*Plan
	accounts map[string]*Account
	policies map[string]OveragePolicy
	changes  map[string]*ChangeReceipt
	overages map[string][]*OverageRecord
	ledger   map[string][]LedgerEntry
	settled  map[string]bool
	blocked  map[string]bool
}

// NewTenantPlanResize 按给定配置创建套餐变更服务。
func NewTenantPlanResize(cfg ResizeConfig) *TenantPlanResize {
	return &TenantPlanResize{
		cfg:      cfg,
		plans:    make(map[string]*Plan),
		accounts: make(map[string]*Account),
		policies: make(map[string]OveragePolicy),
		changes:  make(map[string]*ChangeReceipt),
		overages: make(map[string][]*OverageRecord),
		ledger:   make(map[string][]LedgerEntry),
		settled:  make(map[string]bool),
		blocked:  make(map[string]bool),
	}
}

// Config 返回配置。
func (r *TenantPlanResize) Config() ResizeConfig {
	return r.cfg
}

// RegisterPlan 注册一个套餐。
func (r *TenantPlanResize) RegisterPlan(plan Plan) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(plan.Code) == "" || plan.IncludedUnits <= 0 || plan.PriceCents < 0 {
		return ErrInvalidPlan
	}
	if _, ok := r.plans[plan.Code]; ok {
		return ErrPlanExists
	}
	if r.cfg.MaxPlans > 0 && len(r.plans) >= r.cfg.MaxPlans {
		return ErrPlanLimit
	}
	registered := plan
	r.plans[plan.Code] = &registered
	return nil
}

// OpenAccount 为租户开通账期账户。
func (r *TenantPlanResize) OpenAccount(tenantID, planCode string, cycleStart, cycleEnd int64) (Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(tenantID) == "" {
		return Account{}, ErrInvalidTenant
	}
	if _, ok := r.plans[planCode]; !ok {
		return Account{}, ErrPlanNotFound
	}
	if cycleEnd <= cycleStart {
		return Account{}, ErrInvalidCycle
	}
	if _, ok := r.accounts[tenantID]; ok {
		return Account{}, ErrAccountExists
	}
	account := Account{
		TenantID:   tenantID,
		PlanCode:   planCode,
		CycleStart: cycleStart,
		CycleEnd:   cycleEnd,
		UsageUnits: 0,
	}
	r.accounts[tenantID] = &account
	return account, nil
}

// SelectOveragePolicy 选择租户的超额处置策略。
func (r *TenantPlanResize) SelectOveragePolicy(tenantID string, policy OveragePolicy) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if policy != OverageBlock && policy != OverageBill {
		return ErrInvalidPolicy
	}
	r.policies[tenantID] = policy
	return nil
}

// Policy 返回租户已选择的超额策略。
func (r *TenantPlanResize) Policy(tenantID string) (OveragePolicy, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	policy, ok := r.policies[tenantID]
	return policy, ok
}

// CurrentPlan 返回租户当前套餐。
func (r *TenantPlanResize) CurrentPlan(tenantID string) (Plan, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[tenantID]
	if !ok {
		return Plan{}, false
	}
	plan, ok := r.plans[account.PlanCode]
	if !ok {
		return Plan{}, false
	}
	return *plan, true
}

// Usage 返回租户当前用量。
func (r *TenantPlanResize) Usage(tenantID string) (UsageSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[tenantID]
	if !ok {
		return UsageSnapshot{}, false
	}
	plan, ok := r.plans[account.PlanCode]
	if !ok {
		return UsageSnapshot{}, false
	}
	return UsageSnapshot{
		TenantID: tenantID,
		PlanCode: account.PlanCode,
		Units:    account.UsageUnits,
		Limit:    plan.IncludedUnits,
		Blocked:  r.blocked[tenantID],
	}, true
}

// RecordUsage 累计租户用量。
func (r *TenantPlanResize) RecordUsage(tenantID string, units int) (UsageSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if units <= 0 {
		return UsageSnapshot{}, ErrInvalidUnits
	}
	account, ok := r.accounts[tenantID]
	if !ok {
		return UsageSnapshot{}, ErrAccountNotFound
	}
	plan, ok := r.plans[account.PlanCode]
	if !ok {
		return UsageSnapshot{}, ErrPlanNotFound
	}
	if r.blocked[tenantID] {
		return r.usageSnapshotLocked(tenantID, account, plan), ErrUsageBlocked
	}
	if r.policies[tenantID] == OverageBlock && account.UsageUnits+units > plan.IncludedUnits {
		return r.usageSnapshotLocked(tenantID, account, plan), ErrUsageBlocked
	}
	account.UsageUnits += units
	return r.usageSnapshotLocked(tenantID, account, plan), nil
}

// SubmitChange 提交并立即生效一次套餐变更。
func (r *TenantPlanResize) SubmitChange(req ChangeRequest) (ChangeReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// 同编号请求优先按幂等或冲突处理，保证重复提交只生效一次。
	if existing, ok := r.changes[req.ChangeID]; ok {
		if existing.TenantID != req.TenantID || existing.ToPlan != req.TargetPlan {
			return ChangeReceipt{}, ErrChangeConflict
		}
		return *existing, nil
	}

	account, ok := r.accounts[req.TenantID]
	if !ok {
		return ChangeReceipt{}, ErrAccountNotFound
	}
	target, ok := r.plans[req.TargetPlan]
	if !ok {
		return ChangeReceipt{}, ErrPlanNotFound
	}
	from, ok := r.plans[account.PlanCode]
	if !ok {
		return ChangeReceipt{}, ErrPlanNotFound
	}
	if req.At < account.CycleStart || req.At >= account.CycleEnd {
		return ChangeReceipt{}, ErrCycleClosed
	}

	overageUnits := account.UsageUnits - target.IncludedUnits
	if overageUnits < 0 {
		overageUnits = 0
	}

	policy, hasPolicy := r.policies[req.TenantID]
	if overageUnits > 0 && !hasPolicy {
		return ChangeReceipt{}, ErrPolicyRequired
	}

	// 临界区内完成配额切换、回执落库与超额记录，任何一步失败都不产生部分写入。
	delta := prorationDelta(from.PriceCents, target.PriceCents, account.CycleStart, account.CycleEnd, req.At)
	receipt := &ChangeReceipt{
		ChangeID:     req.ChangeID,
		TenantID:     req.TenantID,
		FromPlan:     from.Code,
		ToPlan:       target.Code,
		State:        ChangeApplied,
		DeltaCents:   delta,
		OverageUnits: overageUnits,
		AppliedAt:    req.At,
	}

	if overageUnits > 0 {
		record := &OverageRecord{
			TenantID: req.TenantID,
			ChangeID: req.ChangeID,
			Units:    overageUnits,
		}
		switch policy {
		case OverageBill:
			record.AmountCents = int64(overageUnits) * target.OverageCents
			record.Status = OverageStatusBilled
		case OverageBlock:
			record.AmountCents = 0
			record.Status = OverageStatusBlocked
			r.blocked[req.TenantID] = true
		}
		receipt.OverageStatus = record.Status
		r.overages[req.TenantID] = append(r.overages[req.TenantID], record)
	}

	account.PlanCode = target.Code
	r.changes[req.ChangeID] = receipt
	return *receipt, nil
}

// ConfirmChange 返回已生效变更的回执。
func (r *TenantPlanResize) ConfirmChange(changeID string) (ChangeReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	receipt, ok := r.changes[changeID]
	if !ok {
		return ChangeReceipt{}, ErrChangeNotFound
	}
	return *receipt, nil
}

// PreviewDelta 试算变更差额，不改变任何状态。
func (r *TenantPlanResize) PreviewDelta(tenantID, targetPlan string, at int64) (ChangeReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[tenantID]
	if !ok {
		return ChangeReceipt{}, ErrAccountNotFound
	}
	target, ok := r.plans[targetPlan]
	if !ok {
		return ChangeReceipt{}, ErrPlanNotFound
	}
	from, ok := r.plans[account.PlanCode]
	if !ok {
		return ChangeReceipt{}, ErrPlanNotFound
	}
	overageUnits := account.UsageUnits - target.IncludedUnits
	if overageUnits < 0 {
		overageUnits = 0
	}
	return ChangeReceipt{
		TenantID:     tenantID,
		FromPlan:     from.Code,
		ToPlan:       target.Code,
		State:        ChangeApplied,
		DeltaCents:   prorationDelta(from.PriceCents, target.PriceCents, account.CycleStart, account.CycleEnd, at),
		OverageUnits: overageUnits,
		AppliedAt:    at,
	}, nil
}

// OverageRecords 返回租户的超额记录。
func (r *TenantPlanResize) OverageRecords(tenantID string) []OverageRecord {
	r.mu.Lock()
	defer r.mu.Unlock()

	records := r.overages[tenantID]
	out := make([]OverageRecord, 0, len(records))
	for _, record := range records {
		out = append(out, *record)
	}
	return out
}

// SettleCycle 结算账期。
func (r *TenantPlanResize) SettleCycle(tenantID string, at int64) (Settlement, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.accounts[tenantID]; !ok {
		return Settlement{}, ErrAccountNotFound
	}
	if r.settled[tenantID] {
		return Settlement{}, ErrCycleSettled
	}

	var deltaCents, overageCents int64
	entries := 0
	for _, receipt := range r.changes {
		if receipt.TenantID != tenantID {
			continue
		}
		deltaCents += receipt.DeltaCents
		r.ledger[tenantID] = append(r.ledger[tenantID], LedgerEntry{
			TenantID:    tenantID,
			ChangeID:    receipt.ChangeID,
			Kind:        "plan_delta",
			AmountCents: receipt.DeltaCents,
		})
		entries++
	}
	for _, record := range r.overages[tenantID] {
		if record.Settled {
			continue
		}
		overageCents += record.AmountCents
		record.Settled = true
		r.ledger[tenantID] = append(r.ledger[tenantID], LedgerEntry{
			TenantID:    tenantID,
			ChangeID:    record.ChangeID,
			Kind:        "overage",
			AmountCents: record.AmountCents,
		})
		entries++
	}

	r.settled[tenantID] = true
	return Settlement{
		TenantID:     tenantID,
		At:           at,
		DeltaCents:   deltaCents,
		OverageCents: overageCents,
		Entries:      entries,
	}, nil
}

// ChangeState 按编号查询变更回执。
func (r *TenantPlanResize) ChangeState(changeID string) (ChangeReceipt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	receipt, ok := r.changes[changeID]
	if !ok {
		return ChangeReceipt{}, false
	}
	return *receipt, true
}

// Ledger 返回租户账期记录。
func (r *TenantPlanResize) Ledger(tenantID string) []LedgerEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	entries := r.ledger[tenantID]
	out := make([]LedgerEntry, len(entries))
	copy(out, entries)
	return out
}

// Snapshot 导出套餐、账户与账目。
func (r *TenantPlanResize) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snap := snapshotData{
		Config:   r.cfg,
		Plans:    make([]Plan, 0, len(r.plans)),
		Accounts: make([]Account, 0, len(r.accounts)),
		Policies: r.policies,
		Changes:  make([]ChangeReceipt, 0, len(r.changes)),
		Overage:  r.overages,
		Ledger:   r.ledger,
		Settled:  r.settled,
		Blocked:  r.blocked,
	}
	for _, plan := range r.plans {
		snap.Plans = append(snap.Plans, *plan)
	}
	for _, account := range r.accounts {
		snap.Accounts = append(snap.Accounts, *account)
	}
	for _, receipt := range r.changes {
		snap.Changes = append(snap.Changes, *receipt)
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore 从导出内容恢复。
func (r *TenantPlanResize) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	next := NewTenantPlanResize(snap.Config)
	next.mu.Lock()
	defer next.mu.Unlock()

	for i := range snap.Plans {
		plan := snap.Plans[i]
		next.plans[plan.Code] = &plan
	}
	for i := range snap.Accounts {
		account := snap.Accounts[i]
		next.accounts[account.TenantID] = &account
	}
	for tenantID, policy := range snap.Policies {
		next.policies[tenantID] = policy
	}
	for i := range snap.Changes {
		receipt := snap.Changes[i]
		next.changes[receipt.ChangeID] = &receipt
	}
	for tenantID, records := range snap.Overage {
		copied := make([]*OverageRecord, len(records))
		for i, record := range records {
			recordCopy := *record
			copied[i] = &recordCopy
		}
		next.overages[tenantID] = copied
	}
	for tenantID, entries := range snap.Ledger {
		copied := make([]LedgerEntry, len(entries))
		copy(copied, entries)
		next.ledger[tenantID] = copied
	}
	for tenantID, settled := range snap.Settled {
		next.settled[tenantID] = settled
	}
	for tenantID, blocked := range snap.Blocked {
		next.blocked[tenantID] = blocked
	}

	// 全部恢复成功后再替换状态，损坏载荷不会影响现有账户。
	r.cfg = next.cfg
	r.plans = next.plans
	r.accounts = next.accounts
	r.policies = next.policies
	r.changes = next.changes
	r.overages = next.overages
	r.ledger = next.ledger
	r.settled = next.settled
	r.blocked = next.blocked
	return nil
}

// prorationDelta 按剩余账期占整期的比例计算变更差额。
// 升档差额为正（补收），降档差额为负（抵扣/退还）；绝对值向下取整到分，尾差归服务提供方。
func prorationDelta(fromPrice, toPrice, cycleStart, cycleEnd, at int64) int64 {
	whole := cycleEnd - cycleStart
	if whole <= 0 {
		return 0
	}
	remaining := cycleEnd - at
	if remaining < 0 {
		remaining = 0
	}
	if remaining > whole {
		remaining = whole
	}
	raw := (toPrice - fromPrice) * remaining / whole
	return raw
}

// usageSnapshotLocked 在已持锁的情况下组装用量视图。
func (r *TenantPlanResize) usageSnapshotLocked(tenantID string, account *Account, plan *Plan) UsageSnapshot {
	return UsageSnapshot{
		TenantID: tenantID,
		PlanCode: account.PlanCode,
		Units:    account.UsageUnits,
		Limit:    plan.IncludedUnits,
		Blocked:  r.blocked[tenantID],
	}
}

// snapshotData 是导出与恢复使用的完整状态载荷。
type snapshotData struct {
	Config   ResizeConfig                `json:"config"`
	Plans    []Plan                      `json:"plans"`
	Accounts []Account                   `json:"accounts"`
	Policies map[string]OveragePolicy    `json:"policies"`
	Changes  []ChangeReceipt             `json:"changes"`
	Overage  map[string][]*OverageRecord `json:"overages"`
	Ledger   map[string][]LedgerEntry    `json:"ledger"`
	Settled  map[string]bool             `json:"settled"`
	Blocked  map[string]bool             `json:"blocked"`
}
