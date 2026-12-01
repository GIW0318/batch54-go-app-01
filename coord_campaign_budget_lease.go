package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidPoolID     = errors.New("invalid budget pool id")
	ErrInvalidLeaseID    = errors.New("invalid lease id")
	ErrInvalidCampaignID = errors.New("invalid campaign id")
	ErrInvalidVoucherID  = errors.New("invalid voucher id")
	ErrInvalidAmount     = errors.New("invalid amount")

	ErrPoolExists    = errors.New("budget pool already exists")
	ErrPoolNotFound  = errors.New("budget pool not found")
	ErrLeaseExists   = errors.New("campaign budget lease already exists")
	ErrLeaseNotFound = errors.New("campaign budget lease not found")
	ErrLeaseLimit    = errors.New("lease count limit reached for pool")
	ErrLeaseState    = errors.New("lease state conflict")

	ErrInsufficientPool = errors.New("budget pool has no available amount")
	ErrLeaseBudget      = errors.New("lease budget exhausted")
	ErrLeaseFrozen      = errors.New("lease spending is frozen")
	ErrLeaseExpired     = errors.New("lease has expired")
	ErrVoucherConflict  = errors.New("voucher already recorded with another amount")
	ErrVoucherState     = errors.New("voucher state conflict")
	ErrCampaignMismatch = errors.New("voucher campaign does not match lease")

	ErrBadSnapshot = errors.New("malformed budget ledger snapshot")
)

// Pool states reported for a budget pool.
const (
	PoolStateAvailable     = "available"
	PoolStateLeased        = "leased"
	PoolStatePendingReturn = "pending_return"
	PoolStateFullyLeased   = "fully_leased"
)

// Lease states reported for a campaign budget lease.
const (
	LeaseStateGranted      = "granted"
	LeaseStateSpending     = "spending"
	LeaseStateRecallFrozen = "recall_frozen"
	LeaseStateSettled      = "settled"
	LeaseStateExpired      = "expired"
)

// Voucher states reported for a spend voucher.
const (
	VoucherStatePending   = "pending"
	VoucherStateCommitted = "committed"
	VoucherStateRejected  = "rejected"
)

const (
	settleRejectReason = "lease settled before voucher was committed"
	expireRejectReason = "lease expired before voucher was committed"
)

// LeaseConfig carries the hard limits of the ledger.
type LeaseConfig struct {
	LeaseTTL         time.Duration
	MaxLeaseAmount   int64
	MaxLeasesPerPool int
}

// BudgetPool is the quarterly budget shared by campaigns. Its balance always
// satisfies Total == Available + Leased + PendingReturn + Spent.
type BudgetPool struct {
	PoolID        string
	Total         int64
	Leased        int64
	PendingReturn int64
	Spent         int64
	Available     int64
	LeaseCount    int
	State         string
}

// CampaignBudgetLease is the amount a campaign may spend.
type CampaignBudgetLease struct {
	LeaseID    string
	PoolID     string
	CampaignID string
	Granted    int64
	Committed  int64
	Pending    int64
	Remaining  int64
	State      string
	GrantedAt  time.Time
	ExpiresAt  time.Time
	FrozenAt   time.Time
	SettledAt  time.Time
}

// SpendVoucher is one spend request issued against a lease.
type SpendVoucher struct {
	VoucherID  string
	LeaseID    string
	CampaignID string
	Amount     int64
	State      string
	CreatedAt  time.Time
	BookedAt   time.Time
	Reason     string
}

// LeaseSettlement is the outcome of recalling or expiring a lease.
type LeaseSettlement struct {
	LeaseID          string
	State            string
	SpentKept        int64
	Returned         int64
	RejectedVouchers []string
	FrozenAt         time.Time
	SettledAt        time.Time
}

// CoordCampaignBudgetLease owns budget pools, leases and spend vouchers.
type CoordCampaignBudgetLease struct {
	mu sync.RWMutex

	cfg LeaseConfig
	now time.Time

	clockSet bool

	pools        map[string]*BudgetPool
	leases       map[string]*CampaignBudgetLease
	vouchers     map[string]*SpendVoucher
	voucherOrder map[string][]string
	settlements  map[string]LeaseSettlement
}

// NewCoordCampaignBudgetLease builds an empty ledger with the given limits.
func NewCoordCampaignBudgetLease(cfg LeaseConfig) *CoordCampaignBudgetLease {
	return &CoordCampaignBudgetLease{
		cfg:          cfg,
		now:          time.Now(),
		pools:        make(map[string]*BudgetPool),
		leases:       make(map[string]*CampaignBudgetLease),
		vouchers:     make(map[string]*SpendVoucher),
		voucherOrder: make(map[string][]string),
		settlements:  make(map[string]LeaseSettlement),
	}
}

// Config returns the limits the ledger was built with.
func (c *CoordCampaignBudgetLease) Config() LeaseConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

// SetNow moves the ledger clock used for lease expiry.
func (c *CoordCampaignBudgetLease) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
	c.clockSet = true
}

// CreatePool opens a budget pool with the given total amount.
func (c *CoordCampaignBudgetLease) CreatePool(poolID string, amount int64) (BudgetPool, error) {
	if isBlank(poolID) {
		return BudgetPool{}, ErrInvalidPoolID
	}
	if amount <= 0 {
		return BudgetPool{}, ErrInvalidAmount
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.pools[poolID]; ok {
		return BudgetPool{}, ErrPoolExists
	}

	pool := &BudgetPool{
		PoolID:    poolID,
		Total:     amount,
		Available: amount,
		State:     PoolStateAvailable,
	}
	c.pools[poolID] = pool
	return *pool, nil
}

// PoolState returns a copy of the pool record.
func (c *CoordCampaignBudgetLease) PoolState(poolID string) (BudgetPool, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	pool, ok := c.pools[poolID]
	if !ok {
		return BudgetPool{}, false
	}
	return *pool, true
}

// GrantLease hands part of a pool to a campaign for the configured lifetime.
func (c *CoordCampaignBudgetLease) GrantLease(poolID, leaseID, campaignID string, amount int64) (CampaignBudgetLease, error) {
	if isBlank(leaseID) {
		return CampaignBudgetLease{}, ErrInvalidLeaseID
	}
	if isBlank(campaignID) {
		return CampaignBudgetLease{}, ErrInvalidCampaignID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if amount <= 0 || amount > c.cfg.MaxLeaseAmount {
		return CampaignBudgetLease{}, ErrInvalidAmount
	}
	pool, ok := c.pools[poolID]
	if !ok {
		return CampaignBudgetLease{}, ErrPoolNotFound
	}
	if _, ok := c.leases[leaseID]; ok {
		return CampaignBudgetLease{}, ErrLeaseExists
	}
	if pool.LeaseCount >= c.cfg.MaxLeasesPerPool {
		return CampaignBudgetLease{}, ErrLeaseLimit
	}
	if pool.Available < amount {
		return CampaignBudgetLease{}, ErrInsufficientPool
	}

	pool.Available -= amount
	pool.Leased += amount
	pool.LeaseCount++
	refreshPoolState(pool)

	lease := &CampaignBudgetLease{
		LeaseID:    leaseID,
		PoolID:     poolID,
		CampaignID: campaignID,
		Granted:    amount,
		Remaining:  amount,
		State:      LeaseStateGranted,
		GrantedAt:  c.now,
		ExpiresAt:  c.now.Add(c.cfg.LeaseTTL),
	}
	c.leases[leaseID] = lease
	return *lease, nil
}

// RecordSpend reserves the voucher amount against the lease.
func (c *CoordCampaignBudgetLease) RecordSpend(leaseID, voucherID, campaignID string, amount int64) (SpendVoucher, error) {
	if isBlank(leaseID) {
		return SpendVoucher{}, ErrInvalidLeaseID
	}
	if isBlank(voucherID) {
		return SpendVoucher{}, ErrInvalidVoucherID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if amount <= 0 || amount > c.cfg.MaxLeaseAmount {
		return SpendVoucher{}, ErrInvalidAmount
	}
	lease, ok := c.leases[leaseID]
	if !ok {
		return SpendVoucher{}, ErrLeaseNotFound
	}

	// A voucher identifier is global and idempotent. It must be settled
	// before applying new-state checks, otherwise a retry after recall or
	// expiry would change an already successful reservation into an error.
	if existing, ok := c.vouchers[voucherID]; ok {
		if existing.Amount != amount {
			return SpendVoucher{}, ErrVoucherConflict
		}
		return *existing, nil
	}

	if campaignID != lease.CampaignID {
		return SpendVoucher{}, ErrCampaignMismatch
	}
	switch lease.State {
	case LeaseStateGranted, LeaseStateSpending:
		if !c.now.Before(lease.ExpiresAt) {
			return SpendVoucher{}, ErrLeaseExpired
		}
	case LeaseStateRecallFrozen:
		return SpendVoucher{}, ErrLeaseFrozen
	default:
		return SpendVoucher{}, ErrLeaseState
	}
	if lease.Remaining < amount {
		return SpendVoucher{}, ErrLeaseBudget
	}

	voucher := &SpendVoucher{
		VoucherID:  voucherID,
		LeaseID:    leaseID,
		CampaignID: campaignID,
		Amount:     amount,
		State:      VoucherStatePending,
		CreatedAt:  c.now,
	}
	lease.Pending += amount
	lease.Remaining -= amount
	if lease.State == LeaseStateGranted {
		lease.State = LeaseStateSpending
	}
	c.vouchers[voucherID] = voucher
	c.voucherOrder[leaseID] = append(c.voucherOrder[leaseID], voucherID)
	return *voucher, nil
}

// CommitVoucher books a reserved voucher into committed spend.
func (c *CoordCampaignBudgetLease) CommitVoucher(voucherID string) (SpendVoucher, error) {
	if isBlank(voucherID) {
		return SpendVoucher{}, ErrInvalidVoucherID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	voucher, ok := c.vouchers[voucherID]
	if !ok {
		return SpendVoucher{}, ErrVoucherState
	}
	if voucher.State == VoucherStateCommitted {
		return *voucher, nil
	}
	if voucher.State != VoucherStatePending {
		return SpendVoucher{}, ErrVoucherState
	}

	lease, ok := c.leases[voucher.LeaseID]
	if !ok {
		return SpendVoucher{}, ErrVoucherState
	}
	if lease.State == LeaseStateSettled || lease.State == LeaseStateExpired {
		return SpendVoucher{}, ErrLeaseState
	}
	if lease.Pending < voucher.Amount {
		return SpendVoucher{}, ErrVoucherState
	}

	lease.Pending -= voucher.Amount
	lease.Committed += voucher.Amount
	voucher.State = VoucherStateCommitted
	voucher.BookedAt = c.now
	return *voucher, nil
}

// RecallLease freezes new spending on a lease.
func (c *CoordCampaignBudgetLease) RecallLease(leaseID string) (CampaignBudgetLease, error) {
	if isBlank(leaseID) {
		return CampaignBudgetLease{}, ErrInvalidLeaseID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	lease, ok := c.leases[leaseID]
	if !ok {
		return CampaignBudgetLease{}, ErrLeaseNotFound
	}
	if lease.State != LeaseStateGranted && lease.State != LeaseStateSpending {
		return CampaignBudgetLease{}, ErrLeaseState
	}
	pool, ok := c.pools[lease.PoolID]
	if !ok || pool.Leased < lease.Granted {
		return CampaignBudgetLease{}, ErrLeaseState
	}

	pool.Leased -= lease.Granted
	pool.PendingReturn += lease.Granted
	refreshPoolState(pool)

	lease.State = LeaseStateRecallFrozen
	lease.FrozenAt = c.now
	return *lease, nil
}

// SettleLease settles a frozen lease, keeping spend and returning the rest.
func (c *CoordCampaignBudgetLease) SettleLease(leaseID string) (LeaseSettlement, error) {
	if isBlank(leaseID) {
		return LeaseSettlement{}, ErrInvalidLeaseID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	lease, ok := c.leases[leaseID]
	if !ok {
		return LeaseSettlement{}, ErrLeaseNotFound
	}
	if lease.State != LeaseStateRecallFrozen {
		return LeaseSettlement{}, ErrLeaseState
	}
	pool, ok := c.pools[lease.PoolID]
	if !ok || pool.PendingReturn < lease.Granted {
		return LeaseSettlement{}, ErrLeaseState
	}

	settlement := c.closeLease(lease, pool, LeaseStateSettled, settleRejectReason)
	c.settlements[leaseID] = settlement
	refreshPoolState(pool)
	return cloneSettlement(settlement), nil
}

// ExpireLease reclaims a lease that reached its expiry time.
func (c *CoordCampaignBudgetLease) ExpireLease(leaseID string) (LeaseSettlement, error) {
	if isBlank(leaseID) {
		return LeaseSettlement{}, ErrInvalidLeaseID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	lease, ok := c.leases[leaseID]
	if !ok {
		return LeaseSettlement{}, ErrLeaseNotFound
	}
	if lease.State != LeaseStateGranted && lease.State != LeaseStateSpending && lease.State != LeaseStateRecallFrozen {
		return LeaseSettlement{}, ErrLeaseState
	}
	if c.now.Before(lease.ExpiresAt) {
		return LeaseSettlement{}, ErrLeaseState
	}
	pool, ok := c.pools[lease.PoolID]
	if !ok {
		return LeaseSettlement{}, ErrLeaseState
	}
	if lease.State == LeaseStateRecallFrozen {
		if pool.PendingReturn < lease.Granted {
			return LeaseSettlement{}, ErrLeaseState
		}
	} else if pool.Leased < lease.Granted {
		return LeaseSettlement{}, ErrLeaseState
	}

	settlement := c.closeLease(lease, pool, LeaseStateExpired, expireRejectReason)
	c.settlements[leaseID] = settlement
	refreshPoolState(pool)
	return cloneSettlement(settlement), nil
}

// LeaseState returns a copy of the lease record.
func (c *CoordCampaignBudgetLease) LeaseState(leaseID string) (CampaignBudgetLease, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	lease, ok := c.leases[leaseID]
	if !ok {
		return CampaignBudgetLease{}, false
	}
	return *lease, true
}

// Vouchers returns the vouchers of a lease in submission order.
func (c *CoordCampaignBudgetLease) Vouchers(leaseID string) []SpendVoucher {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.leases[leaseID]; !ok {
		return nil
	}
	ids := c.voucherOrder[leaseID]
	result := make([]SpendVoucher, 0, len(ids))
	for _, id := range ids {
		if voucher, ok := c.vouchers[id]; ok {
			result = append(result, *voucher)
		}
	}
	return result
}

type ledgerSnapshot struct {
	Version      int                   `json:"version"`
	Now          time.Time             `json:"now"`
	Pools        []BudgetPool          `json:"pools"`
	Leases       []CampaignBudgetLease `json:"leases"`
	Vouchers     []SpendVoucher        `json:"vouchers"`
	VoucherOrder map[string][]string   `json:"voucher_order"`
	Settlements  []LeaseSettlement     `json:"settlements"`
}

// Snapshot serialises pools, leases, vouchers and settlements for recovery.
func (c *CoordCampaignBudgetLease) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	payload := ledgerSnapshot{
		Version:      1,
		Now:          c.now,
		VoucherOrder: make(map[string][]string),
	}
	for _, pool := range c.pools {
		payload.Pools = append(payload.Pools, *pool)
	}
	for _, lease := range c.leases {
		payload.Leases = append(payload.Leases, *lease)
	}
	for _, voucher := range c.vouchers {
		payload.Vouchers = append(payload.Vouchers, *voucher)
	}
	for leaseID, ids := range c.voucherOrder {
		payload.VoucherOrder[leaseID] = append([]string(nil), ids...)
	}
	for _, settlement := range c.settlements {
		payload.Settlements = append(payload.Settlements, cloneSettlement(settlement))
	}

	sort.Slice(payload.Pools, func(i, j int) bool { return payload.Pools[i].PoolID < payload.Pools[j].PoolID })
	sort.Slice(payload.Leases, func(i, j int) bool { return payload.Leases[i].LeaseID < payload.Leases[j].LeaseID })
	sort.Slice(payload.Vouchers, func(i, j int) bool { return payload.Vouchers[i].VoucherID < payload.Vouchers[j].VoucherID })
	sort.Slice(payload.Settlements, func(i, j int) bool { return payload.Settlements[i].LeaseID < payload.Settlements[j].LeaseID })

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore atomically replaces the ledger content with a snapshot payload.
func (c *CoordCampaignBudgetLease) Restore(data []byte) error {
	var payload ledgerSnapshot
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != 1 {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	restoreNow := c.now
	if !c.clockSet && !payload.Now.IsZero() {
		restoreNow = payload.Now
	}
	restored, err := rebuildLedger(payload, c.cfg, restoreNow)
	if err != nil {
		return ErrBadSnapshot
	}

	c.now = restored.now
	c.pools = restored.pools
	c.leases = restored.leases
	c.vouchers = restored.vouchers
	c.voucherOrder = restored.voucherOrder
	c.settlements = restored.settlements
	return nil
}

func (c *CoordCampaignBudgetLease) closeLease(lease *CampaignBudgetLease, pool *BudgetPool, terminalState, rejectReason string) LeaseSettlement {
	rejected := make([]string, 0)
	for _, voucherID := range c.voucherOrder[lease.LeaseID] {
		voucher, ok := c.vouchers[voucherID]
		if !ok || voucher.State != VoucherStatePending {
			continue
		}
		voucher.State = VoucherStateRejected
		voucher.Reason = rejectReason
		rejected = append(rejected, voucher.VoucherID)
	}

	spentKept := lease.Committed
	returned := lease.Granted - spentKept
	if returned < 0 {
		returned = 0
	}

	if lease.State == LeaseStateRecallFrozen {
		pool.PendingReturn -= lease.Granted
	} else {
		pool.Leased -= lease.Granted
	}
	pool.Spent += spentKept
	pool.Available += returned
	if pool.LeaseCount > 0 {
		pool.LeaseCount--
	}

	lease.Pending = 0
	lease.Remaining = 0
	lease.State = terminalState
	lease.SettledAt = c.now

	return LeaseSettlement{
		LeaseID:          lease.LeaseID,
		State:            terminalState,
		SpentKept:        spentKept,
		Returned:         returned,
		RejectedVouchers: rejected,
		FrozenAt:         lease.FrozenAt,
		SettledAt:        c.now,
	}
}

func rebuildLedger(payload ledgerSnapshot, cfg LeaseConfig, now time.Time) (*CoordCampaignBudgetLease, error) {
	restored := &CoordCampaignBudgetLease{
		cfg:          cfg,
		now:          now,
		pools:        make(map[string]*BudgetPool, len(payload.Pools)),
		leases:       make(map[string]*CampaignBudgetLease, len(payload.Leases)),
		vouchers:     make(map[string]*SpendVoucher, len(payload.Vouchers)),
		voucherOrder: make(map[string][]string, len(payload.VoucherOrder)),
		settlements:  make(map[string]LeaseSettlement, len(payload.Settlements)),
	}

	for i := range payload.Pools {
		pool := payload.Pools[i]
		if isBlank(pool.PoolID) || pool.Total <= 0 ||
			pool.Available < 0 || pool.Leased < 0 || pool.PendingReturn < 0 || pool.Spent < 0 ||
			pool.LeaseCount < 0 || !balanced(pool) {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.pools[pool.PoolID]; ok {
			return nil, ErrBadSnapshot
		}
		refreshPoolState(&pool)
		restored.pools[pool.PoolID] = &pool
	}

	for i := range payload.Leases {
		lease := payload.Leases[i]
		if isBlank(lease.LeaseID) || isBlank(lease.CampaignID) ||
			lease.Granted <= 0 ||
			lease.Committed < 0 || lease.Pending < 0 || lease.Remaining < 0 || lease.Committed > lease.Granted {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.pools[lease.PoolID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.leases[lease.LeaseID]; ok {
			return nil, ErrBadSnapshot
		}
		switch lease.State {
		case LeaseStateGranted, LeaseStateSpending, LeaseStateRecallFrozen:
			if lease.Committed+lease.Pending+lease.Remaining != lease.Granted {
				return nil, ErrBadSnapshot
			}
		case LeaseStateSettled, LeaseStateExpired:
			if lease.Pending != 0 || lease.Remaining != 0 {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
		restored.leases[lease.LeaseID] = &lease
	}

	pendingByLease := make(map[string]int64)
	committedByLease := make(map[string]int64)
	for i := range payload.Vouchers {
		voucher := payload.Vouchers[i]
		if isBlank(voucher.VoucherID) || voucher.Amount <= 0 {
			return nil, ErrBadSnapshot
		}
		lease, ok := restored.leases[voucher.LeaseID]
		if !ok || voucher.CampaignID != lease.CampaignID {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.vouchers[voucher.VoucherID]; ok {
			return nil, ErrBadSnapshot
		}
		switch voucher.State {
		case VoucherStatePending:
			if lease.State == LeaseStateSettled || lease.State == LeaseStateExpired {
				return nil, ErrBadSnapshot
			}
			pendingByLease[voucher.LeaseID] += voucher.Amount
		case VoucherStateCommitted:
			committedByLease[voucher.LeaseID] += voucher.Amount
		case VoucherStateRejected:
			if lease.State != LeaseStateSettled && lease.State != LeaseStateExpired {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
		restored.vouchers[voucher.VoucherID] = &voucher
	}

	seenVouchers := make(map[string]bool, len(payload.Vouchers))
	for leaseID, ids := range payload.VoucherOrder {
		if _, ok := restored.leases[leaseID]; !ok {
			return nil, ErrBadSnapshot
		}
		order := make([]string, 0, len(ids))
		for _, voucherID := range ids {
			voucher, ok := restored.vouchers[voucherID]
			if !ok || voucher.LeaseID != leaseID || seenVouchers[voucherID] {
				return nil, ErrBadSnapshot
			}
			seenVouchers[voucherID] = true
			order = append(order, voucherID)
		}
		restored.voucherOrder[leaseID] = order
	}
	if len(seenVouchers) != len(restored.vouchers) {
		return nil, ErrBadSnapshot
	}
	for _, lease := range restored.leases {
		ids := restored.voucherOrder[lease.LeaseID]
		if len(ids) > 0 {
			if pendingByLease[lease.LeaseID] != lease.Pending || committedByLease[lease.LeaseID] != lease.Committed {
				return nil, ErrBadSnapshot
			}
		} else if lease.Pending != 0 || lease.Committed != 0 || pendingByLease[lease.LeaseID] != 0 || committedByLease[lease.LeaseID] != 0 {
			return nil, ErrBadSnapshot
		}
	}

	type poolTotals struct {
		leased        int64
		pendingReturn int64
		spent         int64
		activeCount   int
	}
	totals := make(map[string]poolTotals, len(restored.pools))
	for _, lease := range restored.leases {
		value := totals[lease.PoolID]
		switch lease.State {
		case LeaseStateGranted, LeaseStateSpending:
			value.leased += lease.Granted
			value.activeCount++
		case LeaseStateRecallFrozen:
			value.pendingReturn += lease.Granted
			value.activeCount++
		case LeaseStateSettled, LeaseStateExpired:
			value.spent += lease.Committed
		}
		totals[lease.PoolID] = value
	}
	for poolID, pool := range restored.pools {
		value := totals[poolID]
		if pool.Leased != value.leased || pool.PendingReturn != value.pendingReturn ||
			pool.Spent != value.spent || pool.LeaseCount != value.activeCount {
			return nil, ErrBadSnapshot
		}
	}

	for i := range payload.Settlements {
		settlement := cloneSettlement(payload.Settlements[i])
		lease, ok := restored.leases[settlement.LeaseID]
		if !ok || settlement.State != lease.State ||
			settlement.SpentKept != lease.Committed ||
			settlement.Returned != lease.Granted-lease.Committed {
			return nil, ErrBadSnapshot
		}
		rejected := make([]string, 0)
		for _, voucherID := range restored.voucherOrder[lease.LeaseID] {
			if restored.vouchers[voucherID].State == VoucherStateRejected {
				rejected = append(rejected, voucherID)
			}
		}
		if !sameStrings(settlement.RejectedVouchers, rejected) {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.settlements[settlement.LeaseID]; ok {
			return nil, ErrBadSnapshot
		}
		restored.settlements[settlement.LeaseID] = settlement
	}
	for _, lease := range restored.leases {
		if lease.State == LeaseStateSettled || lease.State == LeaseStateExpired {
			if _, ok := restored.settlements[lease.LeaseID]; !ok {
				return nil, ErrBadSnapshot
			}
		}
	}

	return restored, nil
}

func refreshPoolState(pool *BudgetPool) {
	switch {
	case pool.PendingReturn > 0:
		pool.State = PoolStatePendingReturn
	case pool.Leased > 0 && pool.Available == 0:
		pool.State = PoolStateFullyLeased
	case pool.Leased > 0:
		pool.State = PoolStateLeased
	default:
		pool.State = PoolStateAvailable
	}
}

func balanced(pool BudgetPool) bool {
	return pool.Total == pool.Available+pool.Leased+pool.PendingReturn+pool.Spent
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneSettlement(settlement LeaseSettlement) LeaseSettlement {
	settlement.RejectedVouchers = append([]string(nil), settlement.RejectedVouchers...)
	return settlement
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
