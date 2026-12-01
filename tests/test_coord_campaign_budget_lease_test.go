package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-05"
)

var leaseBaseTime = time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)

func newLeaseBook() *impl.CoordCampaignBudgetLease {
	return impl.NewCoordCampaignBudgetLease(impl.LeaseConfig{
		LeaseTTL:         72 * time.Hour,
		MaxLeaseAmount:   80,
		MaxLeasesPerPool: 4,
	})
}

func openPool(t *testing.T, s *impl.CoordCampaignBudgetLease, poolID string, amount int64) {
	t.Helper()
	pool, err := s.CreatePool(poolID, amount)
	if err != nil {
		t.Fatalf("CreatePool(%q,%d) failed: %v", poolID, amount, err)
	}
	if pool.Total != amount {
		t.Fatalf("pool total = %d, want %d", pool.Total, amount)
	}
}

func grantLease(t *testing.T, s *impl.CoordCampaignBudgetLease, poolID, leaseID, campaignID string, amount int64) impl.CampaignBudgetLease {
	t.Helper()
	lease, err := s.GrantLease(poolID, leaseID, campaignID, amount)
	if err != nil {
		t.Fatalf("GrantLease(%q,%q,%q,%d) failed: %v", poolID, leaseID, campaignID, amount, err)
	}
	return lease
}

func commitSpend(t *testing.T, s *impl.CoordCampaignBudgetLease, leaseID, voucherID, campaignID string, amount int64) impl.SpendVoucher {
	t.Helper()
	if _, err := s.RecordSpend(leaseID, voucherID, campaignID, amount); err != nil {
		t.Fatalf("RecordSpend(%q,%q,%d) failed: %v", leaseID, voucherID, amount, err)
	}
	voucher, err := s.CommitVoucher(voucherID)
	if err != nil {
		t.Fatalf("CommitVoucher(%q) failed: %v", voucherID, err)
	}
	return voucher
}

func TestCreatePoolValidationAndBalance(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)

	pool, err := s.CreatePool("pool-q3", 100)
	if err != nil {
		t.Fatalf("CreatePool(pool-q3) failed: %v", err)
	}
	if pool.Total != 100 || pool.Available != 100 || pool.Leased != 0 || pool.Spent != 0 {
		t.Fatalf("new pool = %+v, want total and available 100 and nothing leased", pool)
	}
	if pool.State != impl.PoolStateAvailable {
		t.Fatalf("new pool state = %q, want %q", pool.State, impl.PoolStateAvailable)
	}
	if _, err := s.CreatePool("pool-q3", 50); !errors.Is(err, impl.ErrPoolExists) {
		t.Fatalf("duplicate CreatePool error = %v, want ErrPoolExists", err)
	}
	if _, err := s.CreatePool("   ", 50); !errors.Is(err, impl.ErrInvalidPoolID) {
		t.Fatalf("blank CreatePool error = %v, want ErrInvalidPoolID", err)
	}
	if _, err := s.CreatePool("pool-zero", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero CreatePool error = %v, want ErrInvalidAmount", err)
	}
}

func TestGrantLeaseRespectsPoolBalance(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)

	lease := grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)
	if lease.Granted != 60 || lease.Remaining != 60 || lease.Committed != 0 {
		t.Fatalf("granted lease = %+v, want granted 60 with full remaining", lease)
	}
	if lease.State != impl.LeaseStateGranted {
		t.Fatalf("lease state = %q, want %q", lease.State, impl.LeaseStateGranted)
	}
	if !lease.ExpiresAt.Equal(leaseBaseTime.Add(72 * time.Hour)) {
		t.Fatalf("lease expiry = %v, want %v", lease.ExpiresAt, leaseBaseTime.Add(72*time.Hour))
	}

	if _, err := s.GrantLease("pool-q3", "lease-b", "camp-b", 50); !errors.Is(err, impl.ErrInsufficientPool) {
		t.Fatalf("overdraw GrantLease error = %v, want ErrInsufficientPool", err)
	}
	if _, ok := s.LeaseState("lease-b"); ok {
		t.Fatal("rejected lease must not be recorded")
	}

	pool, ok := s.PoolState("pool-q3")
	if !ok {
		t.Fatal("PoolState(pool-q3) not found")
	}
	if pool.Leased != 60 || pool.Available != 40 || pool.LeaseCount != 1 {
		t.Fatalf("pool after grant = %+v, want leased 60 available 40 count 1", pool)
	}
	if pool.State != impl.PoolStateLeased {
		t.Fatalf("pool state = %q, want %q", pool.State, impl.PoolStateLeased)
	}
}

func TestGrantLeaseValidation(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)

	if _, err := s.GrantLease("pool-q3", "  ", "camp-a", 10); !errors.Is(err, impl.ErrInvalidLeaseID) {
		t.Fatalf("blank lease id error = %v, want ErrInvalidLeaseID", err)
	}
	if _, err := s.GrantLease("pool-q3", "lease-a", " ", 10); !errors.Is(err, impl.ErrInvalidCampaignID) {
		t.Fatalf("blank campaign error = %v, want ErrInvalidCampaignID", err)
	}
	if _, err := s.GrantLease("pool-q3", "lease-a", "camp-a", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := s.GrantLease("pool-q3", "lease-a", "camp-a", 81); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("over limit amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := s.GrantLease("pool-missing", "lease-a", "camp-a", 10); !errors.Is(err, impl.ErrPoolNotFound) {
		t.Fatalf("unknown pool error = %v, want ErrPoolNotFound", err)
	}

	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 10)
	if _, err := s.GrantLease("pool-q3", "lease-a", "camp-a", 10); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("duplicate lease error = %v, want ErrLeaseExists", err)
	}
}

func TestLeaseEntersSpendingOnFirstVoucher(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)

	voucher, err := s.RecordSpend("lease-a", "v-1", "camp-a", 20)
	if err != nil {
		t.Fatalf("RecordSpend failed: %v", err)
	}
	if voucher.State != impl.VoucherStatePending || voucher.Amount != 20 {
		t.Fatalf("reserved voucher = %+v, want pending amount 20", voucher)
	}

	lease, ok := s.LeaseState("lease-a")
	if !ok {
		t.Fatal("LeaseState(lease-a) not found")
	}
	if lease.State != impl.LeaseStateSpending {
		t.Fatalf("lease state = %q, want %q", lease.State, impl.LeaseStateSpending)
	}
	if lease.Pending != 20 || lease.Committed != 0 || lease.Remaining != 40 {
		t.Fatalf("lease after reserve = %+v, want pending 20 remaining 40", lease)
	}
	if got := len(s.Vouchers("lease-a")); got != 1 {
		t.Fatalf("voucher count = %d, want 1", got)
	}
	pool, ok := s.PoolState("pool-q3")
	if !ok || pool.Leased != 60 || pool.Spent != 0 {
		t.Fatalf("pool after reserve = %+v, want leased 60 spent 0", pool)
	}
}

func TestSpendVoucherIsIdempotent(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)

	if _, err := s.RecordSpend("lease-a", "v-1", "camp-a", 20); err != nil {
		t.Fatalf("first RecordSpend failed: %v", err)
	}
	repeated, err := s.RecordSpend("lease-a", "v-1", "camp-a", 20)
	if err != nil {
		t.Fatalf("second RecordSpend failed: %v", err)
	}
	if repeated.VoucherID != "v-1" || repeated.Amount != 20 {
		t.Fatalf("repeated voucher = %+v, want v-1 amount 20", repeated)
	}
	lease, ok := s.LeaseState("lease-a")
	if !ok || lease.Pending != 20 || lease.Committed != 0 {
		t.Fatalf("lease after duplicate reserve = %+v, want pending 20 committed 0", lease)
	}

	booked, err := s.CommitVoucher("v-1")
	if err != nil {
		t.Fatalf("CommitVoucher failed: %v", err)
	}
	if booked.State != impl.VoucherStateCommitted {
		t.Fatalf("booked voucher state = %q, want %q", booked.State, impl.VoucherStateCommitted)
	}
	again, err := s.CommitVoucher("v-1")
	if err != nil {
		t.Fatalf("repeated CommitVoucher failed: %v", err)
	}
	if again.State != impl.VoucherStateCommitted {
		t.Fatalf("repeated commit state = %q, want %q", again.State, impl.VoucherStateCommitted)
	}

	lease, ok = s.LeaseState("lease-a")
	if !ok {
		t.Fatal("LeaseState(lease-a) not found after commit")
	}
	if lease.Committed != 20 || lease.Pending != 0 || lease.Remaining != 40 {
		t.Fatalf("lease after commit = %+v, want committed 20 pending 0 remaining 40", lease)
	}
	if got := len(s.Vouchers("lease-a")); got != 1 {
		t.Fatalf("voucher count after commit = %d, want 1", got)
	}
	pool, ok := s.PoolState("pool-q3")
	if !ok || pool.Spent != 0 {
		t.Fatalf("pool before settlement = %+v, want spent 0", pool)
	}
}

func TestSpendVoucherConflicts(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)
	if _, err := s.RecordSpend("lease-a", "v-1", "camp-a", 20); err != nil {
		t.Fatalf("RecordSpend(v-1) failed: %v", err)
	}

	if _, err := s.RecordSpend("lease-a", "v-1", "camp-a", 25); !errors.Is(err, impl.ErrVoucherConflict) {
		t.Fatalf("amount conflict error = %v, want ErrVoucherConflict", err)
	}
	if _, err := s.RecordSpend("lease-a", "v-2", "camp-b", 10); !errors.Is(err, impl.ErrCampaignMismatch) {
		t.Fatalf("campaign mismatch error = %v, want ErrCampaignMismatch", err)
	}
	if _, err := s.RecordSpend("lease-a", "   ", "camp-a", 10); !errors.Is(err, impl.ErrInvalidVoucherID) {
		t.Fatalf("blank voucher error = %v, want ErrInvalidVoucherID", err)
	}
	if _, err := s.RecordSpend("lease-a", "v-3", "camp-a", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}

	lease, ok := s.LeaseState("lease-a")
	if !ok || lease.Pending != 20 || lease.Committed != 0 {
		t.Fatalf("lease after rejected vouchers = %+v, want pending 20 committed 0", lease)
	}
	if got := len(s.Vouchers("lease-a")); got != 1 {
		t.Fatalf("voucher count = %d, want 1", got)
	}
}

func TestSpendCappedByLeaseGrant(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 40)
	commitSpend(t, s, "lease-a", "v-1", "camp-a", 30)

	if _, err := s.RecordSpend("lease-a", "v-2", "camp-a", 20); !errors.Is(err, impl.ErrLeaseBudget) {
		t.Fatalf("over budget spend error = %v, want ErrLeaseBudget", err)
	}
	lease, ok := s.LeaseState("lease-a")
	if !ok {
		t.Fatal("LeaseState(lease-a) not found")
	}
	if lease.Committed != 30 || lease.Pending != 0 || lease.Remaining != 10 {
		t.Fatalf("lease after capped spend = %+v, want committed 30 remaining 10", lease)
	}
}

func TestSpendRejectedWhileFrozen(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)
	commitSpend(t, s, "lease-a", "v-1", "camp-a", 30)

	frozen, err := s.RecallLease("lease-a")
	if err != nil {
		t.Fatalf("RecallLease failed: %v", err)
	}
	if frozen.State != impl.LeaseStateRecallFrozen {
		t.Fatalf("recalled lease state = %q, want %q", frozen.State, impl.LeaseStateRecallFrozen)
	}
	if !frozen.FrozenAt.Equal(leaseBaseTime) {
		t.Fatalf("lease frozen at = %v, want %v", frozen.FrozenAt, leaseBaseTime)
	}

	if _, err := s.RecordSpend("lease-a", "v-2", "camp-a", 10); !errors.Is(err, impl.ErrLeaseFrozen) {
		t.Fatalf("spend on frozen lease error = %v, want ErrLeaseFrozen", err)
	}
	lease, ok := s.LeaseState("lease-a")
	if !ok || lease.Committed != 30 || lease.Pending != 0 {
		t.Fatalf("frozen lease = %+v, want committed 30 pending 0", lease)
	}
	if got := len(s.Vouchers("lease-a")); got != 1 {
		t.Fatalf("voucher count = %d, want 1", got)
	}
	pool, ok := s.PoolState("pool-q3")
	if !ok {
		t.Fatal("PoolState(pool-q3) not found")
	}
	if pool.State != impl.PoolStatePendingReturn || pool.PendingReturn != 60 || pool.Leased != 0 {
		t.Fatalf("pool after recall = %+v, want pending return 60 and nothing leased", pool)
	}
}

func TestSettleKeepsCommittedAndReturnsUnspent(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)
	commitSpend(t, s, "lease-a", "v-1", "camp-a", 30)
	if _, err := s.RecallLease("lease-a"); err != nil {
		t.Fatalf("RecallLease failed: %v", err)
	}

	settlement, err := s.SettleLease("lease-a")
	if err != nil {
		t.Fatalf("SettleLease failed: %v", err)
	}
	if settlement.State != impl.LeaseStateSettled {
		t.Fatalf("settlement state = %q, want %q", settlement.State, impl.LeaseStateSettled)
	}
	if settlement.SpentKept != 30 || settlement.Returned != 30 {
		t.Fatalf("settlement = %+v, want spent kept 30 returned 30", settlement)
	}
	if !settlement.SettledAt.Equal(leaseBaseTime) {
		t.Fatalf("settlement time = %v, want %v", settlement.SettledAt, leaseBaseTime)
	}

	lease, ok := s.LeaseState("lease-a")
	if !ok || lease.State != impl.LeaseStateSettled || lease.Remaining != 0 {
		t.Fatalf("settled lease = %+v, want settled with nothing remaining", lease)
	}
	pool, ok := s.PoolState("pool-q3")
	if !ok {
		t.Fatal("PoolState(pool-q3) not found")
	}
	if pool.Spent != 30 || pool.Available != 70 || pool.PendingReturn != 0 || pool.Leased != 0 {
		t.Fatalf("pool after settlement = %+v, want spent 30 available 70", pool)
	}
	if pool.State != impl.PoolStateAvailable {
		t.Fatalf("pool state = %q, want %q", pool.State, impl.PoolStateAvailable)
	}

	reused := grantLease(t, s, "pool-q3", "lease-b", "camp-b", 70)
	if reused.Granted != 70 {
		t.Fatalf("grant after settlement = %+v, want granted 70", reused)
	}
}

func TestSettleAndRecallStateRules(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)

	if _, err := s.SettleLease("lease-a"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("settle before recall error = %v, want ErrLeaseState", err)
	}
	if _, err := s.SettleLease("lease-missing"); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("settle unknown lease error = %v, want ErrLeaseNotFound", err)
	}
	if _, err := s.RecallLease("lease-a"); err != nil {
		t.Fatalf("RecallLease failed: %v", err)
	}
	if _, err := s.SettleLease("lease-a"); err != nil {
		t.Fatalf("SettleLease after recall failed: %v", err)
	}
	if _, err := s.SettleLease("lease-a"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("second settle error = %v, want ErrLeaseState", err)
	}
	if _, err := s.RecallLease("lease-a"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("recall after settle error = %v, want ErrLeaseState", err)
	}
	if _, err := s.RecordSpend("lease-a", "v-late", "camp-a", 5); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("spend after settle error = %v, want ErrLeaseState", err)
	}
}

func TestExpireLeaseReturnsUnspent(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)
	commitSpend(t, s, "lease-a", "v-1", "camp-a", 20)

	s.SetNow(leaseBaseTime.Add(72*time.Hour + time.Minute))
	settlement, err := s.ExpireLease("lease-a")
	if err != nil {
		t.Fatalf("ExpireLease failed: %v", err)
	}
	if settlement.State != impl.LeaseStateExpired {
		t.Fatalf("expiry state = %q, want %q", settlement.State, impl.LeaseStateExpired)
	}
	if settlement.SpentKept != 20 || settlement.Returned != 40 {
		t.Fatalf("expiry settlement = %+v, want spent kept 20 returned 40", settlement)
	}

	lease, ok := s.LeaseState("lease-a")
	if !ok || lease.State != impl.LeaseStateExpired {
		t.Fatalf("expired lease = %+v, want expired", lease)
	}
	pool, ok := s.PoolState("pool-q3")
	if !ok || pool.Spent != 20 || pool.Available != 80 {
		t.Fatalf("pool after expiry = %+v, want spent 20 available 80", pool)
	}
	if _, err := s.ExpireLease("lease-a"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("second expiry error = %v, want ErrLeaseState", err)
	}
}

func TestSpendAfterExpiryRejected(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)

	s.SetNow(leaseBaseTime.Add(73 * time.Hour))
	if _, err := s.RecordSpend("lease-a", "v-1", "camp-a", 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("spend after expiry error = %v, want ErrLeaseExpired", err)
	}
	lease, ok := s.LeaseState("lease-a")
	if !ok || lease.Committed != 0 || lease.Pending != 0 {
		t.Fatalf("lease after rejected spend = %+v, want nothing spent", lease)
	}
	if got := len(s.Vouchers("lease-a")); got != 0 {
		t.Fatalf("voucher count = %d, want 0", got)
	}
	pool, ok := s.PoolState("pool-q3")
	if !ok || pool.Available != 40 {
		t.Fatalf("pool after rejected spend = %+v, want available 40", pool)
	}
}

func TestConcurrentGrantsDoNotOverdraw(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-shared", 100)

	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	granted := 0
	conflicted := 0
	unexpected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := s.GrantLease("pool-shared", fmt.Sprintf("lease-%02d", n), fmt.Sprintf("camp-%02d", n), 30)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				granted++
			case errors.Is(err, impl.ErrInsufficientPool):
				conflicted++
			default:
				unexpected++
			}
		}(i)
	}
	wg.Wait()

	if granted != 3 {
		t.Fatalf("concurrent granted leases = %d, want 3", granted)
	}
	if conflicted != workers-granted {
		t.Fatalf("concurrent conflicts = %d, want %d", conflicted, workers-granted)
	}
	if unexpected != 0 {
		t.Fatalf("unexpected concurrent grant errors = %d, want 0", unexpected)
	}
	pool, ok := s.PoolState("pool-shared")
	if !ok || pool.Leased != 90 || pool.Available != 10 || pool.LeaseCount != 3 {
		t.Fatalf("pool after concurrent grants = %+v, want leased 90 available 10 count 3", pool)
	}
}

func TestSnapshotRestoreKeepsLedger(t *testing.T) {
	s := newLeaseBook()
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-q3", 100)
	grantLease(t, s, "pool-q3", "lease-a", "camp-a", 60)
	commitSpend(t, s, "lease-a", "v-1", "camp-a", 30)
	if _, err := s.RecallLease("lease-a"); err != nil {
		t.Fatalf("RecallLease failed: %v", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newLeaseBook()
	restored.SetNow(leaseBaseTime)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	lease, ok := restored.LeaseState("lease-a")
	if !ok || lease.State != impl.LeaseStateRecallFrozen || lease.Committed != 30 {
		t.Fatalf("restored lease = %+v, want recall_frozen committed 30", lease)
	}
	pool, ok := restored.PoolState("pool-q3")
	if !ok || pool.PendingReturn != 60 || pool.Total != 100 {
		t.Fatalf("restored pool = %+v, want pending return 60", pool)
	}

	settlement, err := restored.SettleLease("lease-a")
	if err != nil {
		t.Fatalf("SettleLease after restore failed: %v", err)
	}
	if settlement.SpentKept != 30 || settlement.Returned != 30 {
		t.Fatalf("settlement after restore = %+v, want kept 30 returned 30", settlement)
	}

	if err := restored.Restore([]byte(`{"pools":[{"pool_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	lease, ok = restored.LeaseState("lease-a")
	if !ok || lease.State != impl.LeaseStateSettled {
		t.Fatalf("lease after malformed restore = %+v, want settled", lease)
	}
}

func TestLeaseCountLimitPerPool(t *testing.T) {
	s := impl.NewCoordCampaignBudgetLease(impl.LeaseConfig{
		LeaseTTL:         24 * time.Hour,
		MaxLeaseAmount:   50,
		MaxLeasesPerPool: 2,
	})
	s.SetNow(leaseBaseTime)
	openPool(t, s, "pool-small", 100)
	grantLease(t, s, "pool-small", "lease-1", "camp-1", 10)
	grantLease(t, s, "pool-small", "lease-2", "camp-2", 10)

	if _, err := s.GrantLease("pool-small", "lease-3", "camp-3", 10); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("third lease error = %v, want ErrLeaseLimit", err)
	}
	if _, err := s.RecallLease("lease-1"); err != nil {
		t.Fatalf("RecallLease(lease-1) failed: %v", err)
	}
	if _, err := s.SettleLease("lease-1"); err != nil {
		t.Fatalf("SettleLease(lease-1) failed: %v", err)
	}
	grantLease(t, s, "pool-small", "lease-3", "camp-3", 10)
	pool, ok := s.PoolState("pool-small")
	if !ok || pool.LeaseCount != 2 {
		t.Fatalf("pool lease count = %+v, want 2 active leases", pool)
	}
}
