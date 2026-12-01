package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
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

// permitSnapshot is the on-wire layout used by Snapshot and Restore.
type permitSnapshot struct {
	Version  int                     `json:"version"`
	Config   PermitPoolConfig        `json:"config"`
	Granted  int                     `json:"granted"`
	Requests []WeightedPermitRequest `json:"requests"`
	Queue    []string                `json:"queue"`
}

// ReqWeightedPermitPool grants permits only as whole blocks of the declared cost.
//
// All mutating operations run inside one mutex so request, grant, release,
// cancel and capacity adjustment are atomic; no other goroutine can observe a
// half-updated ledger.
type ReqWeightedPermitPool struct {
	mu       sync.Mutex
	cfg      PermitPoolConfig
	nowFn    func() time.Time
	requests map[string]*WeightedPermitRequest
	queue    []string
	granted  int
}

// NewReqWeightedPermitPool builds an empty pool with the given budgets.
func NewReqWeightedPermitPool(cfg PermitPoolConfig) *ReqWeightedPermitPool {
	return &ReqWeightedPermitPool{
		cfg:      cfg,
		nowFn:    time.Now,
		requests: make(map[string]*WeightedPermitRequest),
	}
}

// Config returns the pool configuration with the current capacity applied.
func (p *ReqWeightedPermitPool) Config() PermitPoolConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetNow moves the pool clock used for grant and release timestamps.
func (p *ReqWeightedPermitPool) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nowFn = func() time.Time { return now }
}

// SetCapacity applies a new capacity and reports the resulting pool status.
// A downscale never reclaims granted permits: when granted cost exceeds the new
// capacity the pool becomes overcommitted until releases bring it back inside.
func (p *ReqWeightedPermitPool) SetCapacity(capacity int) (PermitPoolStatus, error) {
	if capacity <= 0 {
		return PermitPoolStatus{}, ErrInvalidCapacity
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg.Capacity = capacity
	return p.statusLocked(), nil
}

// Request enqueues a request for the declared cost and tries to grant it whole.
func (p *ReqWeightedPermitPool) Request(requestID string, cost int) (WeightedPermitRequest, error) {
	if strings.TrimSpace(requestID) == "" {
		return WeightedPermitRequest{}, ErrInvalidRequestID
	}
	if cost < MinPermitCost || cost > MaxPermitCost {
		return WeightedPermitRequest{}, ErrInvalidCost
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, ok := p.requests[requestID]; ok {
		if existing.State == PermitStateQueued || existing.State == PermitStateGranted {
			return WeightedPermitRequest{}, ErrRequestExists
		}
		delete(p.requests, requestID)
	}

	if p.overcommittedLocked() {
		return WeightedPermitRequest{}, ErrPoolOvercommitted
	}
	if len(p.queue) >= p.cfg.MaxWaiters {
		return WeightedPermitRequest{}, ErrWaiterLimit
	}

	req := &WeightedPermitRequest{
		RequestID:  requestID,
		Cost:       cost,
		State:      PermitStateQueued,
		EnqueuedAt: p.nowFn(),
	}
	p.requests[requestID] = req
	p.queue = append(p.queue, requestID)

	p.tryGrantLocked()
	return *req, nil
}

// TryGrant attempts to grant every waiter whose whole cost block fits.
//
// Grant policy: waiters are scanned in arrival order; each waiter whose full
// declared cost fits the remaining capacity is granted immediately, while a
// waiter that does not fit is skipped without blocking later, possibly smaller
// waiters. Waiting time therefore decides priority head-first, and cost decides
// whether a particular head is servicable; a waiter is never granted less than
// its declared cost and no granted permit is ever preempted.
func (p *ReqWeightedPermitPool) TryGrant() ([]WeightedPermitRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	granted := p.tryGrantLocked()
	if granted == nil {
		granted = []WeightedPermitRequest{}
	}
	return granted, nil
}

// tryGrantLocked performs one whole-block granting pass. The caller must hold
// p.mu. While overcommitted (granted cost above capacity) nothing is granted.
func (p *ReqWeightedPermitPool) tryGrantLocked() []WeightedPermitRequest {
	if p.overcommittedLocked() {
		return nil
	}
	granted := make([]WeightedPermitRequest, 0)
	kept := p.queue[:0]
	for _, id := range p.queue {
		req := p.requests[id]
		if req == nil || req.State != PermitStateQueued {
			continue
		}
		if p.cfg.Capacity-p.granted >= req.Cost {
			now := p.nowFn()
			req.State = PermitStateGranted
			req.GrantedAt = now
			p.granted += req.Cost
			granted = append(granted, *req)
			continue
		}
		kept = append(kept, id)
	}
	p.queue = kept
	return granted
}

// Release returns the whole block cost of a granted request to the pool.
// Releasing is idempotent per request: a request returns its cost exactly once.
func (p *ReqWeightedPermitPool) Release(requestID string) (WeightedPermitRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	req, ok := p.requests[requestID]
	if !ok {
		return WeightedPermitRequest{}, ErrRequestNotFound
	}
	switch req.State {
	case PermitStateGranted:
		now := p.nowFn()
		req.State = PermitStateReleased
		req.ReleasedAt = now
		p.granted -= req.Cost
		p.tryGrantLocked()
		return *req, nil
	case PermitStateReleased:
		return WeightedPermitRequest{}, ErrAlreadyReleased
	default:
		return WeightedPermitRequest{}, ErrNotGranted
	}
}

// Cancel removes a queued request from the waiter list.
func (p *ReqWeightedPermitPool) Cancel(requestID string) (WeightedPermitRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	req, ok := p.requests[requestID]
	if !ok {
		return WeightedPermitRequest{}, ErrRequestNotFound
	}
	switch req.State {
	case PermitStateQueued:
		req.State = PermitStateCanceled
		kept := p.queue[:0]
		for _, id := range p.queue {
			if id != requestID {
				kept = append(kept, id)
			}
		}
		p.queue = kept
		return *req, nil
	case PermitStateGranted:
		return WeightedPermitRequest{}, ErrNotCancelable
	case PermitStateCanceled:
		return WeightedPermitRequest{}, ErrAlreadyCanceled
	default:
		return WeightedPermitRequest{}, ErrAlreadyCanceled
	}
}

// ExpireWaiters expires queued requests that waited longer than the timeout.
// Timeout is measured from each request's EnqueuedAt, which survives snapshots,
// so waiting time keeps accumulating across restarts.
func (p *ReqWeightedPermitPool) ExpireWaiters(now time.Time) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	expired := 0
	kept := p.queue[:0]
	for _, id := range p.queue {
		req := p.requests[id]
		if req != nil && req.State == PermitStateQueued &&
			now.Sub(req.EnqueuedAt) >= p.cfg.WaitTimeout {
			req.State = PermitStateExpired
			expired++
			continue
		}
		kept = append(kept, id)
	}
	p.queue = kept
	return expired, nil
}

// Status returns the current capacity, granted cost and waiter count.
func (p *ReqWeightedPermitPool) Status() PermitPoolStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statusLocked()
}

func (p *ReqWeightedPermitPool) statusLocked() PermitPoolStatus {
	available := p.cfg.Capacity - p.granted
	overcommitted := p.granted > p.cfg.Capacity
	stage := PoolStageOpen
	switch {
	case overcommitted:
		stage = PoolStageOvercommitted
	case available == 0:
		stage = PoolStageExhausted
	case available*4 < p.cfg.Capacity:
		stage = PoolStageHighWater
	}
	return PermitPoolStatus{
		Capacity:      p.cfg.Capacity,
		Granted:       p.granted,
		Available:     available,
		Waiting:       len(p.queue),
		Overcommitted: overcommitted,
		Stage:         stage,
	}
}

func (p *ReqWeightedPermitPool) overcommittedLocked() bool {
	return p.granted > p.cfg.Capacity
}

// Waiters lists queued requests in arrival order.
func (p *ReqWeightedPermitPool) Waiters() []WeightedPermitRequest {
	p.mu.Lock()
	defer p.mu.Unlock()

	waiters := make([]WeightedPermitRequest, 0, len(p.queue))
	for _, id := range p.queue {
		if req := p.requests[id]; req != nil && req.State == PermitStateQueued {
			waiters = append(waiters, *req)
		}
	}
	return waiters
}

// RequestState returns a copy of one request record.
func (p *ReqWeightedPermitPool) RequestState(requestID string) (WeightedPermitRequest, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	req, ok := p.requests[requestID]
	if !ok {
		return WeightedPermitRequest{}, false
	}
	return *req, true
}

// Snapshot serialises capacity, config, granted cost and every request record
// for recovery. Timestamps are included so waiting time resumes from the
// original enqueue moment after a restart.
func (p *ReqWeightedPermitPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snap := permitSnapshot{
		Version:  1,
		Config:   p.cfg,
		Granted:  p.granted,
		Requests: make([]WeightedPermitRequest, 0, len(p.requests)),
		Queue:    append([]string(nil), p.queue...),
	}
	for _, req := range p.requests {
		snap.Requests = append(snap.Requests, *req)
	}
	return json.Marshal(snap)
}

// Restore replaces the pool content with a snapshot payload. The payload is
// fully decoded and validated before any field is touched, so a malformed
// snapshot leaves the existing ledger intact (all-or-nothing recovery).
func (p *ReqWeightedPermitPool) Restore(data []byte) error {
	var snap permitSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := p.validateSnapshot(&snap); err != nil {
		return err
	}

	requests := make(map[string]*WeightedPermitRequest, len(snap.Requests))
	for i := range snap.Requests {
		req := snap.Requests[i]
		requests[req.RequestID] = &req
	}
	queue := append([]string(nil), snap.Queue...)

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snap.Config
	p.granted = snap.Granted
	p.requests = requests
	p.queue = queue
	return nil
}

func (p *ReqWeightedPermitPool) validateSnapshot(snap *permitSnapshot) error {
	if snap.Version != 1 {
		return ErrBadSnapshot
	}
	if snap.Config.Capacity <= 0 {
		return ErrBadSnapshot
	}
	if snap.Granted < 0 || len(snap.Queue) > snap.Config.MaxWaiters {
		return ErrBadSnapshot
	}

	requests := make(map[string]*WeightedPermitRequest, len(snap.Requests))
	grantedSum := 0
	queued := 0
	for i := range snap.Requests {
		req := &snap.Requests[i]
		if strings.TrimSpace(req.RequestID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := requests[req.RequestID]; dup {
			return ErrBadSnapshot
		}
		if req.Cost < MinPermitCost || req.Cost > MaxPermitCost {
			return ErrBadSnapshot
		}
		switch req.State {
		case PermitStateQueued, PermitStateGranted, PermitStateReleased,
			PermitStateExpired, PermitStateCanceled:
		default:
			return ErrBadSnapshot
		}
		if req.State == PermitStateGranted {
			if req.GrantedAt.IsZero() {
				return ErrBadSnapshot
			}
			grantedSum += req.Cost
		}
		if req.State == PermitStateQueued {
			queued++
		}
		requests[req.RequestID] = req
	}
	if grantedSum != snap.Granted {
		return ErrBadSnapshot
	}
	if queued != len(snap.Queue) {
		return ErrBadSnapshot
	}
	for _, id := range snap.Queue {
		req, ok := requests[id]
		if !ok || req.State != PermitStateQueued {
			return ErrBadSnapshot
		}
	}
	return nil
}
