package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// LeaseConfig carries the hard limits of the ledger.
type LeaseConfig struct {
	LeaseTTL         time.Duration
	MaxLeaseAmount   int64
	MaxLeasesPerPool int
}

// BudgetPool is the quarterly budget shared by campaigns.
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
	cfg LeaseConfig
}

// NewCoordCampaignBudgetLease builds an empty ledger with the given limits.
func NewCoordCampaignBudgetLease(cfg LeaseConfig) *CoordCampaignBudgetLease {
	return &CoordCampaignBudgetLease{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (c *CoordCampaignBudgetLease) Config() LeaseConfig {
	return c.cfg
}

// SetNow moves the ledger clock used for lease expiry.
func (c *CoordCampaignBudgetLease) SetNow(now time.Time) {
}

// CreatePool opens a budget pool with the given total amount.
func (c *CoordCampaignBudgetLease) CreatePool(poolID string, amount int64) (BudgetPool, error) {
	return BudgetPool{}, errNotImplemented
}

// PoolState returns a copy of the pool record.
func (c *CoordCampaignBudgetLease) PoolState(poolID string) (BudgetPool, bool) {
	return BudgetPool{}, false
}

// GrantLease hands part of a pool to a campaign for the configured lifetime.
func (c *CoordCampaignBudgetLease) GrantLease(poolID, leaseID, campaignID string, amount int64) (CampaignBudgetLease, error) {
	return CampaignBudgetLease{}, errNotImplemented
}

// RecordSpend reserves the voucher amount against the lease.
func (c *CoordCampaignBudgetLease) RecordSpend(leaseID, voucherID, campaignID string, amount int64) (SpendVoucher, error) {
	return SpendVoucher{}, errNotImplemented
}

// CommitVoucher books a reserved voucher into committed spend.
func (c *CoordCampaignBudgetLease) CommitVoucher(voucherID string) (SpendVoucher, error) {
	return SpendVoucher{}, errNotImplemented
}

// RecallLease freezes new spending on a lease.
func (c *CoordCampaignBudgetLease) RecallLease(leaseID string) (CampaignBudgetLease, error) {
	return CampaignBudgetLease{}, errNotImplemented
}

// SettleLease settles a frozen lease, keeping spend and returning the rest.
func (c *CoordCampaignBudgetLease) SettleLease(leaseID string) (LeaseSettlement, error) {
	return LeaseSettlement{}, errNotImplemented
}

// ExpireLease reclaims a lease that reached its expiry time.
func (c *CoordCampaignBudgetLease) ExpireLease(leaseID string) (LeaseSettlement, error) {
	return LeaseSettlement{}, errNotImplemented
}

// LeaseState returns a copy of the lease record.
func (c *CoordCampaignBudgetLease) LeaseState(leaseID string) (CampaignBudgetLease, bool) {
	return CampaignBudgetLease{}, false
}

// Vouchers returns the vouchers of a lease in submission order.
func (c *CoordCampaignBudgetLease) Vouchers(leaseID string) []SpendVoucher {
	return nil
}

// Snapshot serialises pools, leases and vouchers for recovery.
func (c *CoordCampaignBudgetLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (c *CoordCampaignBudgetLease) Restore(data []byte) error {
	return errNotImplemented
}
