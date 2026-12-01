package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg RemedyConfig
}

// NewFulfillRemedyCasefile builds an empty casefile with the given quotas.
func NewFulfillRemedyCasefile(cfg RemedyConfig) *FulfillRemedyCasefile {
	return &FulfillRemedyCasefile{cfg: cfg}
}

// Config returns the effective quota and line budgets.
func (f *FulfillRemedyCasefile) Config() RemedyConfig {
	return f.cfg
}

// SetNow moves the casefile clock used for case timestamps.
func (f *FulfillRemedyCasefile) SetNow(now time.Time) {
}

// OpenCase opens a case or returns the unclosed case already holding the key.
func (f *FulfillRemedyCasefile) OpenCase(req OpenCaseRequest) (RemedyCase, bool, error) {
	return RemedyCase{}, false, errNotImplemented
}

// Triage records the severity of an opened case.
func (f *FulfillRemedyCasefile) Triage(caseID, severity string) (RemedyCase, error) {
	return RemedyCase{}, errNotImplemented
}

// ProposeRemedy records the first remedy plan of a triaged case.
func (f *FulfillRemedyCasefile) ProposeRemedy(caseID string, lines []RemedyLine) (RemedyCase, error) {
	return RemedyCase{}, errNotImplemented
}

// ReviseRemedy replaces the plan of a case that is not approved yet.
func (f *FulfillRemedyCasefile) ReviseRemedy(caseID string, lines []RemedyLine) (RemedyCase, error) {
	return RemedyCase{}, errNotImplemented
}

// Approve locks the plan and reserves its cost against both quotas.
func (f *FulfillRemedyCasefile) Approve(caseID, approver string) (RemedyCase, error) {
	return RemedyCase{}, errNotImplemented
}

// ExecuteLine executes the next plan line and records its receipt.
func (f *FulfillRemedyCasefile) ExecuteLine(caseID, lineID, receipt string) (RemedyCase, error) {
	return RemedyCase{}, errNotImplemented
}

// CloseCase closes a case that no longer needs to stay open.
func (f *FulfillRemedyCasefile) CloseCase(caseID, reason string) (RemedyCase, error) {
	return RemedyCase{}, errNotImplemented
}

// FindByKey returns the unclosed case holding a unique anomaly key.
func (f *FulfillRemedyCasefile) FindByKey(key CaseKey) (RemedyCase, bool) {
	return RemedyCase{}, false
}

// CaseState returns a copy of one case record.
func (f *FulfillRemedyCasefile) CaseState(caseID string) (RemedyCase, bool) {
	return RemedyCase{}, false
}

// Cases lists every case of one order in opening order.
func (f *FulfillRemedyCasefile) Cases(orderID string) []RemedyCase {
	return nil
}

// Quota reports how much of the order annual quota is already reserved.
func (f *FulfillRemedyCasefile) Quota(orderID string) OrderQuota {
	return OrderQuota{}
}

// Snapshot serialises cases, plans and reserved quota for recovery.
func (f *FulfillRemedyCasefile) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the casefile content with a snapshot payload.
func (f *FulfillRemedyCasefile) Restore(data []byte) error {
	return errNotImplemented
}
