package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRequestID  = errors.New("invalid permit request id")
	ErrInvalidCost       = errors.New("invalid permit cost")
	ErrInvalidCapacity   = errors.New("invalid pool capacity")
	ErrRequestExists     = errors.New("permit request already exists")
	ErrRequestNotFound   = errors.New("permit request not found")
	ErrWaiterLimit       = errors.New("waiter limit reached")
	ErrPoolOvercommitted = errors.New("pool is overcommitted")
	ErrAlreadyReleased   = errors.New("permit already released")
	ErrNotGranted        = errors.New("permit is not granted")
	ErrAlreadyCanceled   = errors.New("permit already canceled")
	ErrNotCancelable     = errors.New("permit cannot be canceled")
	ErrBadSnapshot       = errors.New("malformed permit pool snapshot")
)

// Cost bounds and request states of the weighted permit pool.
const (
	MinPermitCost = 1
	MaxPermitCost = 8

	PermitStateQueued   = "queued"
	PermitStateGranted  = "granted"
	PermitStateReleased = "released"
	PermitStateExpired  = "expired"
	PermitStateCanceled = "canceled"
)

// Pool stages reported by Status.
const (
	PoolStageOpen          = "open"
	PoolStageHighWater     = "high_water"
	PoolStageExhausted     = "exhausted"
	PoolStageOvercommitted = "overcommitted"
)

// PermitPoolConfig carries the capacity and waiter budgets of the pool.
type PermitPoolConfig struct {
	Capacity    int
	MaxWaiters  int
	WaitTimeout time.Duration
}

// WeightedPermitRequest is one request for a whole block of permit cost.
type WeightedPermitRequest struct {
	RequestID  string
	Cost       int
	State      string
	EnqueuedAt time.Time
	GrantedAt  time.Time
	ReleasedAt time.Time
}

// PermitPoolStatus is a point-in-time view of the pool accounts.
type PermitPoolStatus struct {
	Capacity      int
	Granted       int
	Available     int
	Waiting       int
	Overcommitted bool
	Stage         string
}

// ReqWeightedPermitPool grants permits only as whole blocks of the declared cost.
type ReqWeightedPermitPool struct {
	cfg PermitPoolConfig
}

// NewReqWeightedPermitPool builds an empty pool with the given budgets.
func NewReqWeightedPermitPool(cfg PermitPoolConfig) *ReqWeightedPermitPool {
	return &ReqWeightedPermitPool{cfg: cfg}
}

// Config returns the pool configuration with the current capacity applied.
func (p *ReqWeightedPermitPool) Config() PermitPoolConfig {
	return p.cfg
}

// SetNow moves the pool clock used for grant and release timestamps.
func (p *ReqWeightedPermitPool) SetNow(now time.Time) {
}

// SetCapacity applies a new capacity and reports the resulting pool status.
func (p *ReqWeightedPermitPool) SetCapacity(capacity int) (PermitPoolStatus, error) {
	return PermitPoolStatus{}, errNotImplemented
}

// Request enqueues a request for the declared cost and tries to grant it whole.
func (p *ReqWeightedPermitPool) Request(requestID string, cost int) (WeightedPermitRequest, error) {
	return WeightedPermitRequest{}, errNotImplemented
}

// TryGrant attempts to grant every waiter whose whole cost block fits.
func (p *ReqWeightedPermitPool) TryGrant() ([]WeightedPermitRequest, error) {
	return nil, errNotImplemented
}

// Release returns the whole block cost of a granted request to the pool.
func (p *ReqWeightedPermitPool) Release(requestID string) (WeightedPermitRequest, error) {
	return WeightedPermitRequest{}, errNotImplemented
}

// Cancel removes a queued request from the waiter list.
func (p *ReqWeightedPermitPool) Cancel(requestID string) (WeightedPermitRequest, error) {
	return WeightedPermitRequest{}, errNotImplemented
}

// ExpireWaiters expires queued requests that waited longer than the timeout.
func (p *ReqWeightedPermitPool) ExpireWaiters(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Status returns the current capacity, granted cost and waiter count.
func (p *ReqWeightedPermitPool) Status() PermitPoolStatus {
	return PermitPoolStatus{}
}

// Waiters lists queued requests in arrival order.
func (p *ReqWeightedPermitPool) Waiters() []WeightedPermitRequest {
	return nil
}

// RequestState returns a copy of one request record.
func (p *ReqWeightedPermitPool) RequestState(requestID string) (WeightedPermitRequest, bool) {
	return WeightedPermitRequest{}, false
}

// Snapshot serialises capacity and every request record for recovery.
func (p *ReqWeightedPermitPool) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the pool content with a snapshot payload.
func (p *ReqWeightedPermitPool) Restore(data []byte) error {
	return errNotImplemented
}
