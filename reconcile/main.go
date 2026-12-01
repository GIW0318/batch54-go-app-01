// Command reconcile is the day-cutover reconciliation sample for
// batch54-go-app-commerce-10. It walks the three service-queue tickets
// (late balance vs. forfeiture, cancel-then-refund, paid-without-order)
// and asserts the ledger invariants end to end.
//
// Run:
//
//	go run ./reconcile
package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	impl "gsb/batch54-go-app-commerce-10"
)

var cst = time.FixedZone("CST", 8*60*60)

// t0 is 2026-07-01 09:00:00 +0800, when the morning queue opens and the
// first deposit is paid. The 24h balance window closes at
// 2026-07-02 09:00:00 +0800, after crossing the 00:00 day cutover.
var t0 = time.Date(2026, 7, 1, 9, 0, 0, 0, cst)

type report struct {
	failures int
	checks   int
}

func (r *report) check(name string, ok bool, detail string) {
	r.checks++
	if ok {
		fmt.Printf("  [PASS] %s %s\n", name, detail)
		return
	}
	r.failures++
	fmt.Printf("  [FAIL] %s %s\n", name, detail)
}

func main() {
	rep := &report{}
	cfg := impl.PreorderConfig{MaxPerUser: 1000, MaxBalanceRetries: 2, BalanceWindow: 24 * time.Hour}
	ledger := impl.NewCommercePreorderDeposit(cfg)

	fmt.Println("== 日切前后对账样例：预售尾款同一提交点结算 ==")
	fmt.Printf("基准时刻 t0=%s（CST），尾款窗口 24h，截止=%s\n\n",
		t0.Format("2006-01-02 15:04:05 MST"),
		t0.Add(24*time.Hour).Format("2006-01-02 15:04:05 MST"))

	// ------------------------------------------------------------------
	// 样例 A：跨日切后、截止前付尾款 -> 必须出现订单，且不得再被没收。
	// ------------------------------------------------------------------
	fmt.Println("A. 截止前尾款成功（跨 00:00 日切）：尾款成功必须出现订单")
	ledger.SetNow(t0)
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{
		ID: "RC-OK", UserID: "u-ok", ProductID: "sku-ok",
		DepositAmount: 1000, BalanceAmount: 2000,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "create RC-OK: %v\n", err)
		os.Exit(2)
	}
	dep, err := ledger.PayDeposit("RC-OK", 1000)
	rep.check("A1 定金入账进入尾款待付", err == nil && dep.State == impl.PreorderStateBalanceDue,
		fmt.Sprintf("state=%s depositAt=%s expires=%s", dep.State, dep.DepositPaidAt.Format("15:04:05"), dep.ExpiresAt.Format("2006-01-02 15:04:05")))

	ledger.SetNow(t0.Add(23*time.Hour + 59*time.Minute)) // 2026-07-02 08:59，日切之后、截止之前
	settle, err := ledger.PayBalance("RC-OK", 2000)
	rep.check("A2 尾款支付成功", err == nil, fmt.Sprintf("err=%v", err))
	rep.check("A3 预售单已支付", settle.Preorder.State == impl.PreorderStatePaid,
		fmt.Sprintf("state=%s paidAt=%s", settle.Preorder.State, settle.Preorder.BalancePaidAt.Format("2006-01-02 15:04:05")))
	rep.check("A4 订单标识同点写入且非空", settle.Preorder.OrderID != "" && settle.Order.OrderID == settle.Preorder.OrderID,
		fmt.Sprintf("preorder.OrderID=%q order.OrderID=%q", settle.Preorder.OrderID, settle.Order.OrderID))
	rep.check("A5 订单金额取尾款 2000（定金不抵扣）", settle.Order.Amount == 2000, fmt.Sprintf("order.Amount=%d", settle.Order.Amount))
	rep.check("A6 定金处置=applied 且金额=定金 1000",
		settle.Preorder.Disposition == impl.DispositionApplied && settle.Preorder.DispositionAmount == 1000,
		fmt.Sprintf("disposition=%s amount=%d", settle.Preorder.Disposition, settle.Preorder.DispositionAmount))

	order, err := ledger.ConvertToOrder("RC-OK")
	rep.check("A7 转订单返回同一订单", err == nil && order.OrderID == settle.Order.OrderID && order.Amount == 2000,
		fmt.Sprintf("orderID=%s amount=%d", order.OrderID, order.Amount))

	ledger.SetNow(t0.Add(24*time.Hour + time.Minute)) // 截止后 1 分钟
	_, err = ledger.SettleOverdue("RC-OK")
	rep.check("A8 已支付单逾期结算被拒（尾款先提交，按已支付处理，不得再没收）",
		errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	disp, _ := ledger.DepositDisposition("RC-OK")
	state, _ := ledger.PreorderState("RC-OK")
	rep.check("A9 处置仍为 applied、状态仍 paid、订单仍在",
		disp == impl.DispositionApplied && state.State == impl.PreorderStatePaid && state.OrderID == settle.Order.OrderID,
		fmt.Sprintf("state=%s disposition=%s order=%s", state.State, disp, state.OrderID))
	_, err = ledger.PayBalance("RC-OK", 2000)
	rep.check("A10 重复尾款返回 StateConflict 且不生第二单", errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	fmt.Println()

	// ------------------------------------------------------------------
	// 样例 B：窗口刚过一分钟的逾期 -> 没收，且只有一条处置记录。
	// ------------------------------------------------------------------
	fmt.Println("B. 窗口刚过 1 分钟：逾期没收只能有一条处置记录")
	ledger.SetNow(t0)
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{
		ID: "RC-LATE", UserID: "u-late", ProductID: "sku-late",
		DepositAmount: 1000, BalanceAmount: 2000,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "create RC-LATE: %v\n", err)
		os.Exit(2)
	}
	if _, err := ledger.PayDeposit("RC-LATE", 1000); err != nil {
		fmt.Fprintf(os.Stderr, "pay deposit RC-LATE: %v\n", err)
		os.Exit(2)
	}
	lateNow := t0.Add(24*time.Hour + time.Minute) // 2026-07-02 09:01
	ledger.SetNow(lateNow)
	_, err = ledger.PayBalance("RC-LATE", 2000)
	rep.check("B1 迟到尾款在提交闸口被拒 ErrWindowClosed（不扣款、不建单）",
		errors.Is(err, impl.ErrWindowClosed), fmt.Sprintf("err=%v", err))
	state, _ = ledger.PreorderState("RC-LATE")
	rep.check("B2 拒绝后仍为 balance_due 且无订单",
		state.State == impl.PreorderStateBalanceDue && state.OrderID == "",
		fmt.Sprintf("state=%s orderID=%q attempts=%d", state.State, state.OrderID, state.BalanceAttempts))

	forfeited, err := ledger.SettleOverdue("RC-LATE")
	rep.check("B3 到截止后逾期结算成功 -> forfeited/forfeited/1000",
		err == nil && forfeited.State == impl.PreorderStateForfeited &&
			forfeited.Disposition == impl.DispositionForfeited && forfeited.DispositionAmount == 1000 &&
			forfeited.DispositionAt.Equal(lateNow),
		fmt.Sprintf("state=%s disp=%s amount=%d at=%s", forfeited.State, forfeited.Disposition,
			forfeited.DispositionAmount, forfeited.DispositionAt.Format("15:04:05")))
	_, err = ledger.SettleOverdue("RC-LATE")
	rep.check("B4 重复逾期结算 -> ErrStateConflict", errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	_, err = ledger.ForfeitDeposit("RC-LATE")
	rep.check("B5 再次没收 -> ErrDispositionDone（处置只写一次）", errors.Is(err, impl.ErrDispositionDone), fmt.Sprintf("err=%v", err))
	_, err = ledger.RefundDeposit("RC-LATE")
	rep.check("B6 已没收单退款被拒", errors.Is(err, impl.ErrStateConflict) || errors.Is(err, impl.ErrDispositionDone),
		fmt.Sprintf("err=%v", err))
	disp, _ = ledger.DepositDisposition("RC-LATE")
	state, _ = ledger.PreorderState("RC-LATE")
	rep.check("B7 最终仅一条没收处置：disposition=forfeited，金额/时刻不变",
		disp == impl.DispositionForfeited && state.DispositionAmount == 1000 && state.DispositionAt.Equal(lateNow),
		fmt.Sprintf("disp=%s amount=%d at=%s", disp, state.DispositionAmount, state.DispositionAt.Format("15:04:05")))
	_, err = ledger.ConvertToOrder("RC-LATE")
	rep.check("B8 没收单转订单 -> ErrStateConflict（无正式订单）", errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	fmt.Println()

	// ------------------------------------------------------------------
	// 样例 C：取消 -> 退还 的顺序，以及退还三天后的迟到尾款拒绝。
	// ------------------------------------------------------------------
	fmt.Println("C. 取消预售三天后：先取消（窗口内）再退还，顺序不可颠倒")
	ledger.SetNow(t0)
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{
		ID: "RC-CANCEL", UserID: "u-cancel", ProductID: "sku-cancel",
		DepositAmount: 1000, BalanceAmount: 2000,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "create RC-CANCEL: %v\n", err)
		os.Exit(2)
	}
	if _, err := ledger.PayDeposit("RC-CANCEL", 1000); err != nil {
		fmt.Fprintf(os.Stderr, "pay deposit RC-CANCEL: %v\n", err)
		os.Exit(2)
	}
	cancelAt := t0.Add(6 * time.Hour) // 同日 15:00，窗口内
	ledger.SetNow(cancelAt)
	canceled, err := ledger.CancelPreorder("RC-CANCEL", "客户取消预售")
	rep.check("C1 窗口内取消成功 -> canceled，记录时刻/原因，处置仍 none",
		err == nil && canceled.State == impl.PreorderStateCanceled && canceled.CanceledAt.Equal(cancelAt) &&
			canceled.CancelReason == "客户取消预售" && canceled.Disposition == impl.DispositionNone,
		fmt.Sprintf("state=%s canceledAt=%s disp=%s reason=%q", canceled.State,
			canceled.CanceledAt.Format("2006-01-02 15:04:05"), canceled.Disposition, canceled.CancelReason))
	_, err = ledger.PayBalance("RC-CANCEL", 2000)
	rep.check("C2 取消后尾款支付被拒 ErrStateConflict（不扣款）", errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))

	refundAt := cancelAt.Add(2 * time.Minute)
	ledger.SetNow(refundAt)
	refunded, err := ledger.RefundDeposit("RC-CANCEL")
	rep.check("C3 已取消未处置 -> 退还成功：refunded/1000/时刻",
		err == nil && refunded.Disposition == impl.DispositionRefunded && refunded.DispositionAmount == 1000 &&
			refunded.DispositionAt.Equal(refundAt) && refunded.State == impl.PreorderStateCanceled,
		fmt.Sprintf("disp=%s amount=%d at=%s", refunded.Disposition, refunded.DispositionAmount,
			refunded.DispositionAt.Format("2006-01-02 15:04:05")))
	_, err = ledger.RefundDeposit("RC-CANCEL")
	rep.check("C4 重复退还 -> ErrDispositionDone", errors.Is(err, impl.ErrDispositionDone), fmt.Sprintf("err=%v", err))

	ledger.SetNow(cancelAt.Add(3 * 24 * time.Hour)) // 取消三天后
	_, err = ledger.PayBalance("RC-CANCEL", 2000)
	rep.check("C5 退还三天后的迟到尾款必须拒绝（不再次扣款、不改回 paid）",
		errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	state, _ = ledger.PreorderState("RC-CANCEL")
	rep.check("C6 状态仍 canceled、处置仍 refunded、无订单",
		state.State == impl.PreorderStateCanceled && state.Disposition == impl.DispositionRefunded && state.OrderID == "",
		fmt.Sprintf("state=%s disp=%s order=%q", state.State, state.Disposition, state.OrderID))
	_, err = ledger.CancelPreorder("RC-CANCEL", "again")
	rep.check("C7 重复取消 -> ErrStateConflict", errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	_, err = ledger.SettleOverdue("RC-CANCEL")
	rep.check("C8 已取消单逾期结算 -> ErrStateConflict（不走没收）", errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	_, err = ledger.ForfeitDeposit("RC-CANCEL")
	rep.check("C9 已退还单再没收 -> ErrDispositionDone（处置记录唯一）", errors.Is(err, impl.ErrDispositionDone), fmt.Sprintf("err=%v", err))

	// 顺序反例：未取消直接退款必须被拒，保证“先取消、后退还”。
	ledger.SetNow(t0)
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{
		ID: "RC-ORDER", UserID: "u-order", ProductID: "sku-order",
		DepositAmount: 1000, BalanceAmount: 2000,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "create RC-ORDER: %v\n", err)
		os.Exit(2)
	}
	if _, err := ledger.PayDeposit("RC-ORDER", 1000); err != nil {
		fmt.Fprintf(os.Stderr, "pay deposit RC-ORDER: %v\n", err)
		os.Exit(2)
	}
	_, err = ledger.RefundDeposit("RC-ORDER")
	rep.check("C10 未取消直接退款 -> ErrStateConflict（取消与退还顺序强制）",
		errors.Is(err, impl.ErrStateConflict), fmt.Sprintf("err=%v", err))
	fmt.Println()

	// ------------------------------------------------------------------
	// 样例 D：两路并发尾款支付，只能一路成功、只建一张订单。
	// ------------------------------------------------------------------
	fmt.Println("D. 并发对账：同一预售单两路 PayBalance 只能一路成功")
	concurrentLedger := impl.NewCommercePreorderDeposit(cfg)
	concurrentLedger.SetNow(t0)
	const rounds = 32
	roundWinners := 0
	for round := 0; round < rounds; round++ {
		id := fmt.Sprintf("RC-RACE-%02d", round)
		if _, err := concurrentLedger.CreatePreorder(impl.PreorderSpec{
			ID: id, UserID: "u-race", ProductID: "sku-race",
			DepositAmount: 1000, BalanceAmount: 2000,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "create %s: %v\n", id, err)
			os.Exit(2)
		}
		if _, err := concurrentLedger.PayDeposit(id, 1000); err != nil {
			fmt.Fprintf(os.Stderr, "pay deposit %s: %v\n", id, err)
			os.Exit(2)
		}
		concurrentLedger.SetNow(t0.Add(23*time.Hour + 59*time.Minute + 59*time.Second))

		var wg sync.WaitGroup
		settlements := make([]impl.BalanceSettlement, 2)
		errs := make([]error, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				settlements[idx], errs[idx] = concurrentLedger.PayBalance(id, 2000)
			}(i)
		}
		wg.Wait()

		successes := 0
		winnerOrder := ""
		for i := 0; i < 2; i++ {
			if errs[i] == nil {
				successes++
				winnerOrder = settlements[i].Order.OrderID
			}
		}
		st, ok := concurrentLedger.PreorderState(id)
		order, oerr := concurrentLedger.ConvertToOrder(id)
		invariant := successes == 1 && ok && st.State == impl.PreorderStatePaid &&
			st.OrderID == winnerOrder && oerr == nil && order.OrderID == winnerOrder
		rep.check(fmt.Sprintf("D%02d 并发只成一路且订单唯一", round+1), invariant,
			fmt.Sprintf("success=%d winner=%s finalState=%s orderMatch=%v", successes, winnerOrder, st.State, oerr == nil))
		if invariant {
			roundWinners++
		}
	}
	rep.check("D-汇总 32 轮并发全部满足单成功/单订单", roundWinners == rounds, fmt.Sprintf("winners=%d/%d", roundWinners, rounds))
	fmt.Println()

	// ------------------------------------------------------------------
	// 样例 E：快照/恢复全成或全不成，损坏载荷不改 live 账本。
	// ------------------------------------------------------------------
	fmt.Println("E. 快照恢复：状态、金额、时刻、订单标识一致；损坏载荷保持原样")
	data, err := ledger.Snapshot()
	rep.check("E1 Snapshot 成功", err == nil && len(data) > 0, fmt.Sprintf("bytes=%d", len(data)))

	restored := impl.NewCommercePreorderDeposit(cfg)
	restored.SetNow(t0.Add(4 * 24 * time.Hour))
	if err := restored.Restore(data); err != nil {
		fmt.Fprintf(os.Stderr, "restore: %v\n", err)
		os.Exit(2)
	}
	for _, tc := range []struct {
		id        string
		wantState string
		wantDisp  string
		wantAmt   int64
	}{
		{"RC-OK", impl.PreorderStatePaid, impl.DispositionApplied, 1000},
		{"RC-LATE", impl.PreorderStateForfeited, impl.DispositionForfeited, 1000},
		{"RC-CANCEL", impl.PreorderStateCanceled, impl.DispositionRefunded, 1000},
		{"RC-ORDER", impl.PreorderStateBalanceDue, impl.DispositionNone, 0},
	} {
		st, ok := restored.PreorderState(tc.id)
		rep.check(fmt.Sprintf("E2 恢复 %s", tc.id), ok && st.State == tc.wantState &&
			st.Disposition == tc.wantDisp && st.DispositionAmount == tc.wantAmt,
			fmt.Sprintf("state=%s disp=%s amt=%d order=%q", st.State, st.Disposition, st.DispositionAmount, st.OrderID))
	}
	okOrder, err := restored.ConvertToOrder("RC-OK")
	origOrder, _ := ledger.ConvertToOrder("RC-OK")
	rep.check("E3 恢复后订单标识与原账一致", err == nil && okOrder.OrderID == origOrder.OrderID && okOrder.Amount == 2000,
		fmt.Sprintf("restored=%s original=%s", okOrder.OrderID, origOrder.OrderID))
	refundedState, _ := restored.PreorderState("RC-CANCEL")
	rep.check("E4 恢复后退还时刻一致", refundedState.DispositionAt.Equal(refundAt),
		fmt.Sprintf("restored DispositionAt=%s want=%s", refundedState.DispositionAt.Format("2006-01-02 15:04:05"), refundAt.Format("2006-01-02 15:04:05")))

	before, _ := ledger.PreorderState("RC-OK")
	err = ledger.Restore([]byte(`{"preorders":[{"id":`))
	rep.check("E5 损坏快照返回 ErrBadSnapshot", errors.Is(err, impl.ErrBadSnapshot), fmt.Sprintf("err=%v", err))
	after, _ := ledger.PreorderState("RC-OK")
	origAfter, oerr := ledger.ConvertToOrder("RC-OK")
	rep.check("E6 损坏恢复后现有内容不变", after.State == before.State && after.OrderID == before.OrderID &&
		oerr == nil && origAfter.OrderID == before.OrderID,
		fmt.Sprintf("state=%s order=%s", after.State, after.OrderID))
	fmt.Println()

	fmt.Printf("对账样例复核完成：%d 项检查，%d 项失败\n", rep.checks, rep.failures)
	if rep.failures > 0 {
		os.Exit(1)
	}
	fmt.Println("ALL RECONCILIATION CHECKS PASSED")
}
