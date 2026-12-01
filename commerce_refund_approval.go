package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidPayment         = errors.New("invalid payment")
	ErrPaymentExists          = errors.New("payment already registered")
	ErrPaymentNotFound        = errors.New("payment not found")
	ErrInvalidRequest         = errors.New("invalid refund request")
	ErrRequestExists          = errors.New("refund request already exists")
	ErrRequestNotFound        = errors.New("refund request not found")
	ErrInvalidAmount          = errors.New("invalid refund amount")
	ErrReasonRequired         = errors.New("refund reason is required")
	ErrInvalidLevel           = errors.New("invalid approval level")
	ErrInsufficientRefundable = errors.New("insufficient refundable balance")
	ErrInvalidApprover        = errors.New("invalid approver")
	ErrSelfApproval           = errors.New("applicant cannot approve own refund")
	ErrDuplicateApprover      = errors.New("approver already approved this request")
	ErrStateConflict          = errors.New("refund request state conflict")
	ErrNotApproved            = errors.New("refund request is not executable")
	ErrChannelPending         = errors.New("channel result is still pending")
	ErrAlreadyRefunded        = errors.New("refund request already refunded")
	ErrAttemptsExhausted      = errors.New("channel attempts exhausted")
	ErrBadSnapshot            = errors.New("malformed refund snapshot")
)

// Refund request states.
const (
	RefundRequested  = "requested"
	RefundApproved   = "approved"
	RefundProcessing = "processing"
	RefundRefunded   = "refunded"
	RefundRejected   = "rejected"
	RefundFailed     = "failed"
)

// Channel result states.
const (
	ChannelNotStarted = "not_started"
	ChannelPending    = "pending"
	ChannelSucceeded  = "succeeded"
	ChannelFailed     = "failed"
)

// RefundConfig carries the hard limits of the approval flow.
type RefundConfig struct {
	MaxLevels    int
	MaxAmount    int64
	ChannelDelay time.Duration
	MaxAttempts  int
}

// Payment tracks the money already refunded and currently reserved.
type Payment struct {
	ID       string
	Amount   int64
	Refunded int64
	Reserved int64
}

// RefundSpec is the submission payload of one refund request.
type RefundSpec struct {
	RequestID string
	PaymentID string
	Amount    int64
	Reason    string
	Level     int
	Applicant string
}

// RefundRequest is the persisted approval and execution record.
type RefundRequest struct {
	ID              string
	PaymentID       string
	Amount          int64
	Reason          string
	State           string
	Level           int
	Approvals       []string
	Applicant       string
	ChannelRef      string
	ChannelAttempts int
	FailureReason   string
	CreatedAt       time.Time
	ApprovedAt      time.Time
	SettledAt       time.Time
}

// ChannelResult is the authoritative result observed from the payment channel.
type ChannelResult struct {
	RequestID  string
	Status     string
	ChannelRef string
	ObservedAt time.Time
}

// CommerceRefundApproval owns refund approvals, reservations and executions.
type CommerceRefundApproval struct {
	mu       sync.Mutex
	cfg      RefundConfig
	now      time.Time
	payments map[string]*Payment
	requests map[string]*refundRecord
	order    []string
}

type refundRecord struct {
	req       RefundRequest
	settlesAt time.Time
}

// NewCommerceRefundApproval builds an empty refund approval book.
func NewCommerceRefundApproval(cfg RefundConfig) *CommerceRefundApproval {
	return &CommerceRefundApproval{
		cfg:      cfg,
		payments: make(map[string]*Payment),
		requests: make(map[string]*refundRecord),
	}
}

// Config returns the limits the approval book was built with.
func (g *CommerceRefundApproval) Config() RefundConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the approval clock.
func (g *CommerceRefundApproval) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterPayment registers a payment that can be partially refunded.
func (g *CommerceRefundApproval) RegisterPayment(paymentID string, amount int64) (Payment, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(paymentID) == "" {
		return Payment{}, ErrInvalidPayment
	}
	if amount <= 0 || amount > g.cfg.MaxAmount {
		return Payment{}, ErrInvalidAmount
	}
	if _, ok := g.payments[paymentID]; ok {
		return Payment{}, ErrPaymentExists
	}
	p := &Payment{ID: paymentID, Amount: amount}
	g.payments[paymentID] = p
	return *p, nil
}

// SubmitRefund validates and records a refund request.
func (g *CommerceRefundApproval) SubmitRefund(spec RefundSpec) (RefundRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(spec.RequestID) == "" || strings.TrimSpace(spec.PaymentID) == "" {
		return RefundRequest{}, ErrInvalidRequest
	}
	p, ok := g.payments[spec.PaymentID]
	if !ok {
		return RefundRequest{}, ErrPaymentNotFound
	}
	if spec.Amount <= 0 || spec.Amount > g.cfg.MaxAmount {
		return RefundRequest{}, ErrInvalidAmount
	}
	if strings.TrimSpace(spec.Reason) == "" {
		return RefundRequest{}, ErrReasonRequired
	}
	if spec.Level < 1 || spec.Level > g.cfg.MaxLevels {
		return RefundRequest{}, ErrInvalidLevel
	}
	if _, ok := g.requests[spec.RequestID]; ok {
		return RefundRequest{}, ErrRequestExists
	}
	if spec.Amount > refundableLocked(p) {
		return RefundRequest{}, ErrInsufficientRefundable
	}

	rec := &refundRecord{
		req: RefundRequest{
			ID:        spec.RequestID,
			PaymentID: spec.PaymentID,
			Amount:    spec.Amount,
			Reason:    strings.TrimSpace(spec.Reason),
			State:     RefundRequested,
			Level:     spec.Level,
			Applicant: spec.Applicant,
			CreatedAt: g.now,
		},
	}
	g.requests[spec.RequestID] = rec
	g.order = append(g.order, spec.RequestID)
	return cloneRequest(rec.req), nil
}

// Approve records one approval level or reserves the balance on final approval.
func (g *CommerceRefundApproval) Approve(requestID, approver string) (RefundRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.requests[requestID]
	if !ok {
		return RefundRequest{}, ErrRequestNotFound
	}
	if rec.req.State != RefundRequested {
		return RefundRequest{}, ErrStateConflict
	}
	approver = strings.TrimSpace(approver)
	if approver == "" {
		return RefundRequest{}, ErrInvalidApprover
	}
	if approver == strings.TrimSpace(rec.req.Applicant) {
		return RefundRequest{}, ErrSelfApproval
	}
	for _, prior := range rec.req.Approvals {
		if prior == approver {
			return RefundRequest{}, ErrDuplicateApprover
		}
	}

	approvals := append(append([]string(nil), rec.req.Approvals...), approver)
	if len(approvals) < rec.req.Level {
		rec.req.Approvals = approvals
		return cloneRequest(rec.req), nil
	}

	p, ok := g.payments[rec.req.PaymentID]
	if !ok {
		return RefundRequest{}, ErrPaymentNotFound
	}
	if refundableLocked(p) < rec.req.Amount {
		return RefundRequest{}, ErrInsufficientRefundable
	}
	p.Reserved += rec.req.Amount
	rec.req.Approvals = approvals
	rec.req.State = RefundApproved
	rec.req.ApprovedAt = g.now
	return cloneRequest(rec.req), nil
}

// Reject closes a request that has not reached final approval.
func (g *CommerceRefundApproval) Reject(requestID, approver, reason string) (RefundRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.requests[requestID]
	if !ok {
		return RefundRequest{}, ErrRequestNotFound
	}
	if rec.req.State != RefundRequested {
		return RefundRequest{}, ErrStateConflict
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return RefundRequest{}, ErrReasonRequired
	}
	rec.req.State = RefundRejected
	rec.req.FailureReason = reason
	return cloneRequest(rec.req), nil
}

// RefundableBalance returns the amount still available for new refunds.
func (g *CommerceRefundApproval) RefundableBalance(paymentID string) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	p, ok := g.payments[paymentID]
	if !ok {
		return 0, ErrPaymentNotFound
	}
	return refundableLocked(p), nil
}

// ExecuteRefund dispatches an approved request to the payment channel.
func (g *CommerceRefundApproval) ExecuteRefund(requestID string) (RefundRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.requests[requestID]
	if !ok {
		return RefundRequest{}, ErrRequestNotFound
	}
	p, ok := g.payments[rec.req.PaymentID]
	if !ok {
		return RefundRequest{}, ErrPaymentNotFound
	}

	switch rec.req.State {
	case RefundRefunded:
		return RefundRequest{}, ErrAlreadyRefunded
	case RefundRequested, RefundRejected:
		return RefundRequest{}, ErrNotApproved
	case RefundApproved:
		g.dispatchLocked(rec)
		return cloneRequest(rec.req), nil
	case RefundFailed:
		if rec.req.ChannelAttempts >= g.cfg.MaxAttempts {
			return RefundRequest{}, ErrAttemptsExhausted
		}
		if refundableLocked(p) < rec.req.Amount {
			return RefundRequest{}, ErrInsufficientRefundable
		}
		p.Reserved += rec.req.Amount
		g.dispatchLocked(rec)
		return cloneRequest(rec.req), nil
	case RefundProcessing:
		result := g.queryChannelLocked(rec, p)
		if result.Status == ChannelPending {
			return RefundRequest{}, ErrChannelPending
		}
		return cloneRequest(rec.req), nil
	default:
		return RefundRequest{}, ErrStateConflict
	}
}

// QueryChannel reads the authoritative channel result and books it once.
func (g *CommerceRefundApproval) QueryChannel(requestID string) (ChannelResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.requests[requestID]
	if !ok {
		return ChannelResult{}, ErrRequestNotFound
	}
	p, ok := g.payments[rec.req.PaymentID]
	if !ok {
		return ChannelResult{}, ErrPaymentNotFound
	}
	return g.queryChannelLocked(rec, p), nil
}

// ReportChannelResult applies a channel callback to a processing request.
func (g *CommerceRefundApproval) ReportChannelResult(requestID string, succeeded bool, detail string) (RefundRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.requests[requestID]
	if !ok {
		return RefundRequest{}, ErrRequestNotFound
	}
	p, ok := g.payments[rec.req.PaymentID]
	if !ok {
		return RefundRequest{}, ErrPaymentNotFound
	}

	switch rec.req.State {
	case RefundRefunded, RefundFailed:
		// Settlement is terminal; duplicate or late callbacks must not move money again.
		return cloneRequest(rec.req), nil
	case RefundProcessing:
		detail = strings.TrimSpace(detail)
		if succeeded {
			g.settleSuccessLocked(rec, p, detail)
		} else {
			g.settleFailureLocked(rec, p, detail)
		}
		return cloneRequest(rec.req), nil
	default:
		return RefundRequest{}, ErrStateConflict
	}
}

// ReleaseReservation frees the balance reserved by an approved request.
func (g *CommerceRefundApproval) ReleaseReservation(requestID, reason string) (RefundRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.requests[requestID]
	if !ok {
		return RefundRequest{}, ErrRequestNotFound
	}
	if rec.req.State != RefundApproved {
		return RefundRequest{}, ErrStateConflict
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return RefundRequest{}, ErrReasonRequired
	}
	p, ok := g.payments[rec.req.PaymentID]
	if !ok {
		return RefundRequest{}, ErrPaymentNotFound
	}
	p.Reserved -= rec.req.Amount
	if p.Reserved < 0 {
		p.Reserved = 0
	}
	rec.req.State = RefundFailed
	rec.req.FailureReason = reason
	rec.req.SettledAt = g.now
	return cloneRequest(rec.req), nil
}

// ListHistory returns every request of one payment in submission order.
func (g *CommerceRefundApproval) ListHistory(paymentID string) []RefundRequest {
	g.mu.Lock()
	defer g.mu.Unlock()

	history := make([]RefundRequest, 0)
	for _, id := range g.order {
		rec, ok := g.requests[id]
		if !ok || rec.req.PaymentID != paymentID {
			continue
		}
		history = append(history, cloneRequest(rec.req))
	}
	return history
}

func refundableLocked(p *Payment) int64 {
	balance := p.Amount - p.Refunded - p.Reserved
	if balance < 0 {
		return 0
	}
	return balance
}

func cloneRequest(req RefundRequest) RefundRequest {
	req.Approvals = append([]string(nil), req.Approvals...)
	return req
}

func (g *CommerceRefundApproval) dispatchLocked(rec *refundRecord) {
	rec.req.ChannelAttempts++
	rec.req.State = RefundProcessing
	rec.req.ChannelRef = fmt.Sprintf("channel-%s-%d", rec.req.ID, rec.req.ChannelAttempts)
	rec.req.FailureReason = ""
	rec.req.SettledAt = time.Time{}
	rec.settlesAt = g.now.Add(g.cfg.ChannelDelay)
}

func (g *CommerceRefundApproval) queryChannelLocked(rec *refundRecord, p *Payment) ChannelResult {
	result := ChannelResult{RequestID: rec.req.ID, ObservedAt: g.now, ChannelRef: rec.req.ChannelRef}
	switch rec.req.State {
	case RefundRefunded:
		result.Status = ChannelSucceeded
	case RefundFailed:
		result.Status = ChannelFailed
	case RefundProcessing:
		if g.now.Before(rec.settlesAt) {
			result.Status = ChannelPending
			return result
		}
		g.settleSuccessLocked(rec, p, rec.req.ChannelRef)
		result.ChannelRef = rec.req.ChannelRef
		result.Status = ChannelSucceeded
	default:
		result.Status = ChannelNotStarted
	}
	return result
}

func (g *CommerceRefundApproval) settleSuccessLocked(rec *refundRecord, p *Payment, channelRef string) {
	if rec.req.State == RefundRefunded {
		return
	}
	p.Reserved -= rec.req.Amount
	if p.Reserved < 0 {
		p.Reserved = 0
	}
	p.Refunded += rec.req.Amount
	rec.req.State = RefundRefunded
	rec.req.FailureReason = ""
	if channelRef != "" {
		rec.req.ChannelRef = channelRef
	}
	rec.req.SettledAt = g.now
}

func (g *CommerceRefundApproval) settleFailureLocked(rec *refundRecord, p *Payment, detail string) {
	p.Reserved -= rec.req.Amount
	if p.Reserved < 0 {
		p.Reserved = 0
	}
	rec.req.State = RefundFailed
	rec.req.FailureReason = detail
	rec.req.SettledAt = g.now
}

type refundRequestSnapshot struct {
	Request   RefundRequest `json:"request"`
	SettlesAt time.Time     `json:"settles_at"`
}

type refundSnapshot struct {
	Now      time.Time               `json:"now"`
	Payments []Payment               `json:"payments"`
	Requests []refundRequestSnapshot `json:"requests"`
	Order    []string                `json:"order"`
}

// Snapshot serialises payments, requests and channel timers for recovery.
func (g *CommerceRefundApproval) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := refundSnapshot{Now: g.now}
	paymentIDs := make([]string, 0, len(g.payments))
	for id := range g.payments {
		paymentIDs = append(paymentIDs, id)
	}
	sort.Strings(paymentIDs)
	for _, id := range paymentIDs {
		snap.Payments = append(snap.Payments, *g.payments[id])
	}
	snap.Order = append([]string(nil), g.order...)
	for _, id := range g.order {
		rec, ok := g.requests[id]
		if !ok {
			continue
		}
		snap.Requests = append(snap.Requests, refundRequestSnapshot{
			Request:   cloneRequest(rec.req),
			SettlesAt: rec.settlesAt,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the approval book with a snapshot payload.
func (g *CommerceRefundApproval) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return ErrBadSnapshot
	}
	var snap refundSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := g.validateSnapshotLocked(&snap); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	payments := make(map[string]*Payment, len(snap.Payments))
	for i := range snap.Payments {
		p := snap.Payments[i]
		payments[p.ID] = &p
	}
	requests := make(map[string]*refundRecord, len(snap.Requests))
	for _, rs := range snap.Requests {
		requests[rs.Request.ID] = &refundRecord{
			req:       cloneRequest(rs.Request),
			settlesAt: rs.SettlesAt,
		}
	}
	g.now = snap.Now
	g.payments = payments
	g.requests = requests
	g.order = append([]string(nil), snap.Order...)
	return nil
}

func (g *CommerceRefundApproval) validateSnapshotLocked(snap *refundSnapshot) error {
	if len(snap.Order) != len(snap.Requests) {
		return errors.New("request order does not match request records")
	}

	payments := make(map[string]*Payment, len(snap.Payments))
	for i := range snap.Payments {
		p := snap.Payments[i]
		if strings.TrimSpace(p.ID) == "" {
			return errors.New("blank payment id")
		}
		if _, ok := payments[p.ID]; ok {
			return errors.New("duplicate payment id")
		}
		if p.Amount <= 0 || p.Refunded < 0 || p.Reserved < 0 {
			return errors.New("invalid payment ledger")
		}
		if p.Refunded > p.Amount || p.Reserved > p.Amount-p.Refunded {
			return errors.New("payment ledger exceeds amount")
		}
		cp := p
		payments[p.ID] = &cp
	}

	requests := make(map[string]*refundRecord, len(snap.Requests))
	for _, rs := range snap.Requests {
		req := rs.Request
		if strings.TrimSpace(req.ID) == "" {
			return errors.New("blank request id")
		}
		if _, ok := requests[req.ID]; ok {
			return errors.New("duplicate request id")
		}
		p, ok := payments[req.PaymentID]
		if !ok {
			return errors.New("request refers to unknown payment")
		}
		if req.Amount <= 0 || req.Amount > p.Amount {
			return errors.New("invalid request amount")
		}
		switch req.State {
		case RefundRequested, RefundApproved, RefundProcessing, RefundRefunded, RefundRejected, RefundFailed:
		default:
			return errors.New("invalid request state")
		}
		if req.Level < 1 || len(req.Approvals) > req.Level {
			return errors.New("invalid approval chain")
		}
		if req.ChannelAttempts < 0 {
			return errors.New("invalid channel attempts")
		}
		seen := make(map[string]bool, len(req.Approvals))
		for _, approver := range req.Approvals {
			if strings.TrimSpace(approver) == "" || seen[approver] {
				return errors.New("invalid approval chain")
			}
			if approver == strings.TrimSpace(req.Applicant) {
				return errors.New("invalid approval chain")
			}
			seen[approver] = true
		}
		requests[req.ID] = &refundRecord{req: cloneRequest(req), settlesAt: rs.SettlesAt}
	}

	orderSeen := make(map[string]bool, len(snap.Order))
	for _, id := range snap.Order {
		if _, ok := requests[id]; !ok || orderSeen[id] {
			return errors.New("invalid request order")
		}
		orderSeen[id] = true
	}

	refunded := make(map[string]int64, len(payments))
	reserved := make(map[string]int64, len(payments))
	for _, rec := range requests {
		req := rec.req
		switch req.State {
		case RefundApproved, RefundProcessing:
			reserved[req.PaymentID] += req.Amount
		case RefundRefunded:
			refunded[req.PaymentID] += req.Amount
		}
	}
	for id, p := range payments {
		if refunded[id] != p.Refunded || reserved[id] != p.Reserved {
			return errors.New("payment ledger does not match requests")
		}
	}
	return nil
}
