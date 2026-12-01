package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCase       = errors.New("invalid remedy case arguments")
	ErrInvalidSeverity   = errors.New("invalid severity")
	ErrInvalidAnomaly    = errors.New("invalid anomaly type")
	ErrInvalidRemedyType = errors.New("invalid remedy type")
	ErrCaseNotFound      = errors.New("remedy case not found")
	ErrCaseState         = errors.New("remedy case state conflict")
	ErrPlanLocked        = errors.New("remedy plan locked")
	ErrQuotaExceeded     = errors.New("remedy quota exceeded")
	ErrLineNotFound      = errors.New("remedy line not found")
	ErrLineOrder         = errors.New("remedy line out of order")
	ErrLineExecuted      = errors.New("remedy line already executed")
	ErrBadSnapshot       = errors.New("malformed remedy snapshot")
)

// Remedy case states.
const (
	CaseStateOpened       = "opened"
	CaseStateTriaged      = "triaged"
	CaseStateProposed     = "proposed"
	CaseStateApproved     = "approved"
	CaseStateExecuting    = "executing"
	CaseStateExecuted     = "executed"
	CaseStateManualReview = "manual_review"
	CaseStateClosed       = "closed"
)

// Anomaly types and delivery nodes accepted by OpenCase.
const (
	AnomalyShortage = "shortage"
	AnomalyDamaged  = "damaged"
	AnomalyLost     = "lost"

	NodePack     = "pack"
	NodeTransit  = "transit"
	NodeDelivery = "delivery"
)

// Remedy kinds sharing the same quota.
const (
	RemedyReship = "reship"
	RemedyRefund = "refund"
)

// Severity levels accepted by Triage.
const (
	SeverityLow    = "low"
	SeverityMedium = "medium"
	SeverityHigh   = "high"
)

// RemedyConfig carries the quota and line budgets of the casefile.
type RemedyConfig struct {
	CaseQuotaLimit   int64
	OrderAnnualLimit int64
	MaxLinesPerCase  int
}

// CaseKey is the unique key of one anomaly: order line, anomaly type and node.
type CaseKey struct {
	OrderLineID string
	AnomalyType string
	Node        string
}

// OpenCaseRequest is the intake form of one remedy case.
type OpenCaseRequest struct {
	OrderID string
	Key     CaseKey
	Lines   []string
}

// RemedyLine is one proposed remedy line.
type RemedyLine struct {
	LineID     string
	RemedyType string
	Quantity   int
	UnitCost   int64
	Cost       int64
	Executed   bool
	Receipt    string
}

// RemedyCase is the case record with plan, lock and execution watermark.
type RemedyCase struct {
	CaseID       string
	OrderID      string
	Key          CaseKey
	Lines        []string
	Severity     string
	State        string
	Plan         []RemedyLine
	TotalCost    int64
	PlanLocked   bool
	Watermark    int
	ApprovedBy   string
	ManualReview bool
	Reason       string
	OpenedAt     time.Time
	ApprovedAt   time.Time
	ClosedAt     time.Time
}

// OrderQuota is the annual remedy quota of one order.
type OrderQuota struct {
	OrderID   string
	Limit     int64
	Used      int64
	Remaining int64
}

// FulfillRemedyCasefile owns remedy cases, plan locking and quota reservation.
type FulfillRemedyCasefile struct {
	mu            sync.RWMutex
	cfg           RemedyConfig
	now           time.Time
	nextCaseSeq   uint64
	casesByID     map[string]*RemedyCase
	caseOrder     []string
	openKeys      map[CaseKey]string
	reservedByOrd map[string]int64
}

type remedySnapshot struct {
	Version          int              `json:"version"`
	Cases            []RemedyCase     `json:"cases"`
	OrderUsed        map[string]int64 `json:"order_used"`
	NextCaseSequence uint64           `json:"next_case_sequence"`
}

// NewFulfillRemedyCasefile builds an empty casefile with the given quotas.
func NewFulfillRemedyCasefile(cfg RemedyConfig) *FulfillRemedyCasefile {
	return &FulfillRemedyCasefile{
		cfg:           cfg,
		now:           time.Now(),
		casesByID:     make(map[string]*RemedyCase),
		openKeys:      make(map[CaseKey]string),
		reservedByOrd: make(map[string]int64),
	}
}

// Config returns the effective quota and line budgets.
func (f *FulfillRemedyCasefile) Config() RemedyConfig {
	return f.cfg
}

// SetNow moves the casefile clock used for case timestamps.
func (f *FulfillRemedyCasefile) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()
	f.now = now
}

// OpenCase opens a case or returns the unclosed case already holding the key.
func (f *FulfillRemedyCasefile) OpenCase(req OpenCaseRequest) (RemedyCase, bool, error) {
	if err := validateOpenRequest(req, f.cfg.MaxLinesPerCase); err != nil {
		return RemedyCase{}, false, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	if caseID, ok := f.openKeys[req.Key]; ok {
		if current, exists := f.casesByID[caseID]; exists && current.State != CaseStateClosed {
			return cloneRemedyCase(*current), false, nil
		}
		delete(f.openKeys, req.Key)
	}

	caseID := f.nextCaseIDLocked()
	remedyCase := &RemedyCase{
		CaseID:   caseID,
		OrderID:  req.OrderID,
		Key:      req.Key,
		Lines:    append([]string(nil), req.Lines...),
		State:    CaseStateOpened,
		OpenedAt: f.now,
	}
	f.casesByID[caseID] = remedyCase
	f.caseOrder = append(f.caseOrder, caseID)
	f.openKeys[req.Key] = caseID
	return cloneRemedyCase(*remedyCase), true, nil
}

// Triage records the severity of an opened case.
func (f *FulfillRemedyCasefile) Triage(caseID, severity string) (RemedyCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, ErrCaseNotFound
	}
	if current.State != CaseStateOpened {
		return cloneRemedyCase(*current), ErrCaseState
	}
	if !validSeverity(severity) {
		return cloneRemedyCase(*current), ErrInvalidSeverity
	}

	current.Severity = severity
	current.State = CaseStateTriaged
	return cloneRemedyCase(*current), nil
}

// ProposeRemedy records the first remedy plan of a triaged case.
func (f *FulfillRemedyCasefile) ProposeRemedy(caseID string, lines []RemedyLine) (RemedyCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, ErrCaseNotFound
	}
	if current.State != CaseStateTriaged {
		return cloneRemedyCase(*current), ErrCaseState
	}

	plan, total, err := validateRemedyPlan(lines, f.cfg.MaxLinesPerCase)
	if err != nil {
		return cloneRemedyCase(*current), err
	}
	if f.quotaExceededLocked(current.OrderID, total) {
		f.moveToManualReviewLocked(current, plan, total)
		return cloneRemedyCase(*current), ErrQuotaExceeded
	}

	current.Plan = plan
	current.TotalCost = total
	current.State = CaseStateProposed
	current.PlanLocked = false
	current.Watermark = 0
	current.ApprovedBy = ""
	current.ApprovedAt = time.Time{}
	current.ManualReview = false
	current.Reason = ""
	return cloneRemedyCase(*current), nil
}

// ReviseRemedy replaces the plan of a case that is not approved yet.
func (f *FulfillRemedyCasefile) ReviseRemedy(caseID string, lines []RemedyLine) (RemedyCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, ErrCaseNotFound
	}
	if current.PlanLocked {
		return cloneRemedyCase(*current), ErrPlanLocked
	}
	if current.State != CaseStateProposed && current.State != CaseStateManualReview {
		return cloneRemedyCase(*current), ErrCaseState
	}

	plan, total, err := validateRemedyPlan(lines, f.cfg.MaxLinesPerCase)
	if err != nil {
		return cloneRemedyCase(*current), err
	}
	if f.quotaExceededLocked(current.OrderID, total) {
		f.moveToManualReviewLocked(current, plan, total)
		return cloneRemedyCase(*current), ErrQuotaExceeded
	}

	current.Plan = plan
	current.TotalCost = total
	current.State = CaseStateProposed
	current.PlanLocked = false
	current.Watermark = 0
	current.ApprovedBy = ""
	current.ApprovedAt = time.Time{}
	current.ManualReview = false
	current.Reason = ""
	return cloneRemedyCase(*current), nil
}

// Approve locks the plan and reserves its cost against both quotas.
func (f *FulfillRemedyCasefile) Approve(caseID, approver string) (RemedyCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, ErrCaseNotFound
	}
	if current.State != CaseStateProposed || current.PlanLocked || len(current.Plan) == 0 {
		return cloneRemedyCase(*current), ErrCaseState
	}
	if f.quotaExceededLocked(current.OrderID, current.TotalCost) {
		f.moveToManualReviewLocked(current, cloneRemedyPlan(current.Plan), current.TotalCost)
		return cloneRemedyCase(*current), ErrQuotaExceeded
	}

	f.reservedByOrd[current.OrderID] += current.TotalCost
	current.PlanLocked = true
	current.State = CaseStateApproved
	current.Watermark = 0
	current.ApprovedBy = approver
	current.ApprovedAt = f.now
	current.ManualReview = false
	current.Reason = ""
	return cloneRemedyCase(*current), nil
}

// ExecuteLine executes the next plan line and records its receipt.
func (f *FulfillRemedyCasefile) ExecuteLine(caseID, lineID, receipt string) (RemedyCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, ErrCaseNotFound
	}
	if strings.TrimSpace(receipt) == "" {
		return cloneRemedyCase(*current), ErrInvalidCase
	}
	if current.State != CaseStateApproved && current.State != CaseStateExecuting {
		return cloneRemedyCase(*current), ErrCaseState
	}

	lineIndex := -1
	for i := range current.Plan {
		if current.Plan[i].LineID == lineID {
			lineIndex = i
			break
		}
	}
	if lineIndex < 0 {
		return cloneRemedyCase(*current), ErrLineNotFound
	}
	if current.Plan[lineIndex].Executed || lineIndex < current.Watermark {
		return cloneRemedyCase(*current), ErrLineExecuted
	}
	if lineIndex != current.Watermark {
		return cloneRemedyCase(*current), ErrLineOrder
	}

	current.Plan[lineIndex].Executed = true
	current.Plan[lineIndex].Receipt = receipt
	current.Watermark++
	if current.Watermark == len(current.Plan) {
		current.State = CaseStateExecuted
	} else {
		current.State = CaseStateExecuting
	}
	return cloneRemedyCase(*current), nil
}

// CloseCase closes a case that no longer needs to stay open.
func (f *FulfillRemedyCasefile) CloseCase(caseID, reason string) (RemedyCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()

	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, ErrCaseNotFound
	}
	if strings.TrimSpace(reason) == "" {
		return cloneRemedyCase(*current), ErrInvalidCase
	}
	if current.State == CaseStateExecuting || current.State == CaseStateClosed {
		return cloneRemedyCase(*current), ErrCaseState
	}

	current.State = CaseStateClosed
	current.Reason = reason
	current.ClosedAt = f.now
	if holder, exists := f.openKeys[current.Key]; exists && holder == current.CaseID {
		delete(f.openKeys, current.Key)
	}
	return cloneRemedyCase(*current), nil
}

// FindByKey returns the unclosed case holding a unique anomaly key.
func (f *FulfillRemedyCasefile) FindByKey(key CaseKey) (RemedyCase, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.casesByID == nil {
		return RemedyCase{}, false
	}

	holder, ok := f.openKeys[key]
	if !ok {
		return RemedyCase{}, false
	}
	current, ok := f.casesByID[holder]
	if !ok || current.State == CaseStateClosed {
		return RemedyCase{}, false
	}
	return cloneRemedyCase(*current), true
}

// CaseState returns a copy of one case record.
func (f *FulfillRemedyCasefile) CaseState(caseID string) (RemedyCase, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.casesByID == nil {
		return RemedyCase{}, false
	}
	current, ok := f.casesByID[caseID]
	if !ok {
		return RemedyCase{}, false
	}
	return cloneRemedyCase(*current), true
}

// Cases lists every case of one order in opening order.
func (f *FulfillRemedyCasefile) Cases(orderID string) []RemedyCase {
	f.mu.RLock()
	defer f.mu.RUnlock()

	result := make([]RemedyCase, 0)
	for _, caseID := range f.caseOrder {
		current, ok := f.casesByID[caseID]
		if ok && current.OrderID == orderID {
			result = append(result, cloneRemedyCase(*current))
		}
	}
	return result
}

// Quota reports how much of the order annual quota is already reserved.
func (f *FulfillRemedyCasefile) Quota(orderID string) OrderQuota {
	f.mu.RLock()
	defer f.mu.RUnlock()

	quota := OrderQuota{
		OrderID: orderID,
		Limit:   f.cfg.OrderAnnualLimit,
		Used:    f.reservedByOrd[orderID],
	}
	quota.Remaining = quota.Limit - quota.Used
	if quota.Remaining < 0 {
		quota.Remaining = 0
	}
	return quota
}

// Snapshot serialises cases, plans and reserved quota for recovery.
func (f *FulfillRemedyCasefile) Snapshot() ([]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	cases := make([]RemedyCase, 0, len(f.caseOrder))
	for _, caseID := range f.caseOrder {
		if current, ok := f.casesByID[caseID]; ok {
			cases = append(cases, cloneRemedyCase(*current))
		}
	}
	used := make(map[string]int64, len(f.reservedByOrd))
	for orderID, amount := range f.reservedByOrd {
		used[orderID] = amount
	}

	return json.Marshal(remedySnapshot{
		Version:          1,
		Cases:            cases,
		OrderUsed:        used,
		NextCaseSequence: f.nextCaseSeq,
	})
}

// Restore replaces the casefile content with a snapshot payload.
func (f *FulfillRemedyCasefile) Restore(data []byte) error {
	var snapshot *remedySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot == nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 0 && snapshot.Version != 1 {
		return ErrBadSnapshot
	}

	casesByID := make(map[string]*RemedyCase, len(snapshot.Cases))
	openKeys := make(map[CaseKey]string, len(snapshot.Cases))
	caseOrder := make([]string, 0, len(snapshot.Cases))
	reserved := make(map[string]int64)

	for i := range snapshot.Cases {
		current := cloneRemedyCase(snapshot.Cases[i])
		if err := validateStoredCase(current, f.cfg); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := casesByID[current.CaseID]; exists {
			return ErrBadSnapshot
		}
		if current.State != CaseStateClosed {
			if _, exists := openKeys[current.Key]; exists {
				return ErrBadSnapshot
			}
			openKeys[current.Key] = current.CaseID
		}
		if current.PlanLocked {
			if current.TotalCost > math.MaxInt64-reserved[current.OrderID] {
				return ErrBadSnapshot
			}
			reserved[current.OrderID] += current.TotalCost
		}
		casesByID[current.CaseID] = &current
		caseOrder = append(caseOrder, current.CaseID)
	}

	used := make(map[string]int64, len(snapshot.OrderUsed))
	for orderID, amount := range snapshot.OrderUsed {
		if strings.TrimSpace(orderID) == "" || amount < 0 {
			return ErrBadSnapshot
		}
		if f.cfg.OrderAnnualLimit < 0 || amount > f.cfg.OrderAnnualLimit {
			return ErrBadSnapshot
		}
		if amount != reserved[orderID] {
			return ErrBadSnapshot
		}
		used[orderID] = amount
	}
	for orderID, amount := range reserved {
		if used[orderID] != amount {
			return ErrBadSnapshot
		}
	}

	nextSequence := snapshot.NextCaseSequence
	for caseID := range casesByID {
		if sequence, ok := caseSequence(caseID); ok && sequence > nextSequence {
			nextSequence = sequence
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitLocked()
	f.casesByID = casesByID
	f.openKeys = openKeys
	f.caseOrder = caseOrder
	f.reservedByOrd = used
	f.nextCaseSeq = nextSequence
	return nil
}

func (f *FulfillRemedyCasefile) ensureInitLocked() {
	if f.casesByID == nil {
		f.casesByID = make(map[string]*RemedyCase)
	}
	if f.openKeys == nil {
		f.openKeys = make(map[CaseKey]string)
	}
	if f.reservedByOrd == nil {
		f.reservedByOrd = make(map[string]int64)
	}
	if f.now.IsZero() {
		f.now = time.Now()
	}
}

func (f *FulfillRemedyCasefile) nextCaseIDLocked() string {
	for {
		f.nextCaseSeq++
		caseID := fmt.Sprintf("case-%d", f.nextCaseSeq)
		if _, exists := f.casesByID[caseID]; !exists {
			return caseID
		}
	}
}

func (f *FulfillRemedyCasefile) quotaExceededLocked(orderID string, total int64) bool {
	if total < 0 || f.cfg.CaseQuotaLimit < 0 || total > f.cfg.CaseQuotaLimit {
		return true
	}
	if f.cfg.OrderAnnualLimit < 0 {
		return true
	}
	used, ok := f.reservedByOrd[orderID]
	if !ok {
		used = 0
	}
	if used < 0 || used > f.cfg.OrderAnnualLimit {
		return true
	}
	return total > f.cfg.OrderAnnualLimit-used
}

func (f *FulfillRemedyCasefile) moveToManualReviewLocked(current *RemedyCase, plan []RemedyLine, total int64) {
	current.Plan = plan
	current.TotalCost = total
	current.State = CaseStateManualReview
	current.PlanLocked = false
	current.Watermark = 0
	current.ApprovedBy = ""
	current.ApprovedAt = time.Time{}
	current.ManualReview = true
	current.Reason = ""
}

func validateOpenRequest(req OpenCaseRequest, maxLines int) error {
	if strings.TrimSpace(req.OrderID) == "" || strings.TrimSpace(req.Key.OrderLineID) == "" {
		return ErrInvalidCase
	}
	if !validAnomaly(req.Key.AnomalyType) {
		return ErrInvalidAnomaly
	}
	if !validNode(req.Key.Node) {
		return ErrInvalidCase
	}
	return validateLineList(req.Lines, maxLines)
}

func validateLineList(lines []string, maxLines int) error {
	if len(lines) == 0 || maxLines <= 0 || len(lines) > maxLines {
		return ErrInvalidCase
	}
	seen := make(map[string]struct{}, len(lines))
	for _, lineID := range lines {
		if strings.TrimSpace(lineID) == "" {
			return ErrInvalidCase
		}
		if _, exists := seen[lineID]; exists {
			return ErrInvalidCase
		}
		seen[lineID] = struct{}{}
	}
	return nil
}

func validateRemedyPlan(lines []RemedyLine, maxLines int) ([]RemedyLine, int64, error) {
	if len(lines) == 0 || maxLines <= 0 || len(lines) > maxLines {
		return nil, 0, ErrInvalidCase
	}

	plan := make([]RemedyLine, len(lines))
	seen := make(map[string]struct{}, len(lines))
	var total int64
	for i, line := range lines {
		if strings.TrimSpace(line.LineID) == "" {
			return nil, 0, ErrInvalidCase
		}
		if _, exists := seen[line.LineID]; exists {
			return nil, 0, ErrInvalidCase
		}
		seen[line.LineID] = struct{}{}
		if !validRemedyType(line.RemedyType) {
			return nil, 0, ErrInvalidRemedyType
		}
		if line.Quantity <= 0 || line.UnitCost <= 0 {
			return nil, 0, ErrInvalidCase
		}
		quantity := int64(line.Quantity)
		if quantity > math.MaxInt64/line.UnitCost {
			return nil, 0, ErrInvalidCase
		}
		cost := quantity * line.UnitCost
		if cost > math.MaxInt64-total {
			return nil, 0, ErrInvalidCase
		}
		total += cost
		plan[i] = RemedyLine{
			LineID:     line.LineID,
			RemedyType: line.RemedyType,
			Quantity:   line.Quantity,
			UnitCost:   line.UnitCost,
			Cost:       cost,
		}
	}
	return plan, total, nil
}

func validateStoredCase(current RemedyCase, cfg RemedyConfig) error {
	if strings.TrimSpace(current.CaseID) == "" ||
		strings.TrimSpace(current.OrderID) == "" ||
		strings.TrimSpace(current.Key.OrderLineID) == "" ||
		!validAnomaly(current.Key.AnomalyType) ||
		!validNode(current.Key.Node) {
		return ErrBadSnapshot
	}
	if err := validateLineList(current.Lines, cfg.MaxLinesPerCase); err != nil {
		return ErrBadSnapshot
	}
	if !validState(current.State) {
		return ErrBadSnapshot
	}
	if current.State == CaseStateOpened {
		if current.Severity != "" {
			return ErrBadSnapshot
		}
	} else if current.Severity != "" && !validSeverity(current.Severity) {
		return ErrBadSnapshot
	}
	if current.State != CaseStateOpened && current.State != CaseStateClosed && !validSeverity(current.Severity) {
		return ErrBadSnapshot
	}

	if current.PlanLocked {
		if current.State != CaseStateApproved &&
			current.State != CaseStateExecuting &&
			current.State != CaseStateExecuted &&
			current.State != CaseStateClosed {
			return ErrBadSnapshot
		}
		if current.ApprovedAt.IsZero() {
			return ErrBadSnapshot
		}
		if len(current.Plan) == 0 || current.TotalCost <= 0 || current.ManualReview {
			return ErrBadSnapshot
		}
	} else if current.ApprovedBy != "" || !current.ApprovedAt.IsZero() {
		return ErrBadSnapshot
	}
	if current.State == CaseStateManualReview && !current.ManualReview {
		return ErrBadSnapshot
	}
	if current.State != CaseStateManualReview && current.State != CaseStateClosed && current.ManualReview {
		return ErrBadSnapshot
	}

	if current.State == CaseStateOpened || current.State == CaseStateTriaged {
		if len(current.Plan) != 0 || current.TotalCost != 0 || current.Watermark != 0 {
			return ErrBadSnapshot
		}
	} else if current.State == CaseStateProposed ||
		current.State == CaseStateManualReview ||
		current.State == CaseStateApproved ||
		current.State == CaseStateExecuting ||
		current.State == CaseStateExecuted {
		if len(current.Plan) == 0 {
			return ErrBadSnapshot
		}
	}

	if len(current.Plan) > 0 {
		computed, total, err := validateRemedyPlan(current.Plan, cfg.MaxLinesPerCase)
		if err != nil || total != current.TotalCost {
			return ErrBadSnapshot
		}
		for i := range computed {
			if computed[i].Cost != current.Plan[i].Cost {
				return ErrBadSnapshot
			}
		}
	}
	if current.TotalCost < 0 {
		return ErrBadSnapshot
	}
	if !current.ManualReview && current.TotalCost > cfg.CaseQuotaLimit {
		return ErrBadSnapshot
	}
	if current.Watermark < 0 || current.Watermark > len(current.Plan) {
		return ErrBadSnapshot
	}
	if !current.PlanLocked && current.Watermark != 0 {
		return ErrBadSnapshot
	}
	for i := range current.Plan {
		executed := i < current.Watermark
		if current.Plan[i].Executed != executed {
			return ErrBadSnapshot
		}
		if executed && strings.TrimSpace(current.Plan[i].Receipt) == "" {
			return ErrBadSnapshot
		}
		if !executed && current.Plan[i].Receipt != "" {
			return ErrBadSnapshot
		}
	}

	switch current.State {
	case CaseStateApproved, CaseStateProposed, CaseStateManualReview:
		if current.Watermark != 0 {
			return ErrBadSnapshot
		}
	case CaseStateExecuting:
		if current.Watermark == 0 || current.Watermark >= len(current.Plan) {
			return ErrBadSnapshot
		}
	case CaseStateExecuted:
		if current.Watermark != len(current.Plan) {
			return ErrBadSnapshot
		}
	case CaseStateClosed:
		if strings.TrimSpace(current.Reason) == "" || current.ClosedAt.IsZero() {
			return ErrBadSnapshot
		}
	}
	if current.State != CaseStateClosed && (!current.ClosedAt.IsZero() || current.Reason != "") {
		return ErrBadSnapshot
	}
	return nil
}

func validAnomaly(anomaly string) bool {
	switch anomaly {
	case AnomalyShortage, AnomalyDamaged, AnomalyLost:
		return true
	default:
		return false
	}
}

func validNode(node string) bool {
	switch node {
	case NodePack, NodeTransit, NodeDelivery:
		return true
	default:
		return false
	}
}

func validSeverity(severity string) bool {
	switch severity {
	case SeverityLow, SeverityMedium, SeverityHigh:
		return true
	default:
		return false
	}
}

func validRemedyType(remedyType string) bool {
	switch remedyType {
	case RemedyReship, RemedyRefund:
		return true
	default:
		return false
	}
}

func validState(state string) bool {
	switch state {
	case CaseStateOpened,
		CaseStateTriaged,
		CaseStateProposed,
		CaseStateApproved,
		CaseStateExecuting,
		CaseStateExecuted,
		CaseStateManualReview,
		CaseStateClosed:
		return true
	default:
		return false
	}
}

func cloneRemedyCase(current RemedyCase) RemedyCase {
	current.Lines = append([]string(nil), current.Lines...)
	current.Plan = cloneRemedyPlan(current.Plan)
	return current
}

func cloneRemedyPlan(plan []RemedyLine) []RemedyLine {
	if plan == nil {
		return nil
	}
	return append([]RemedyLine(nil), plan...)
}

func caseSequence(caseID string) (uint64, bool) {
	if !strings.HasPrefix(caseID, "case-") {
		return 0, false
	}
	sequence, err := strconv.ParseUint(strings.TrimPrefix(caseID, "case-"), 10, 64)
	if err != nil {
		return 0, false
	}
	return sequence, true
}
