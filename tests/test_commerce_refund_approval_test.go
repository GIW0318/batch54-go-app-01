package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-06"
)

var refundBaseTime = time.Date(2026, 7, 8, 14, 20, 0, 0, time.UTC)

func newRefundApproval() *impl.CommerceRefundApproval {
	return impl.NewCommerceRefundApproval(impl.RefundConfig{
		MaxLevels:    3,
		MaxAmount:    100000,
		ChannelDelay: 30 * time.Second,
		MaxAttempts:  2,
	})
}

func registerPayment(t *testing.T, g *impl.CommerceRefundApproval, paymentID string, amount int64) impl.Payment {
	t.Helper()
	payment, err := g.RegisterPayment(paymentID, amount)
	if err != nil {
		t.Fatalf("RegisterPayment(%q) failed: %v", paymentID, err)
	}
	return payment
}

func submitRefund(t *testing.T, g *impl.CommerceRefundApproval, requestID, paymentID string, amount int64, level int, applicant string) impl.RefundRequest {
	t.Helper()
	req, err := g.SubmitRefund(impl.RefundSpec{
		RequestID: requestID,
		PaymentID: paymentID,
		Amount:    amount,
		Reason:    "customer request " + requestID,
		Level:     level,
		Applicant: applicant,
	})
	if err != nil {
		t.Fatalf("SubmitRefund(%q) failed: %v", requestID, err)
	}
	return req
}

func approveRefund(t *testing.T, g *impl.CommerceRefundApproval, requestID, approver string) impl.RefundRequest {
	t.Helper()
	req, err := g.Approve(requestID, approver)
	if err != nil {
		t.Fatalf("Approve(%q, %q) failed: %v", requestID, approver, err)
	}
	return req
}

func TestRegisterPaymentValidation(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)

	if _, err := g.RegisterPayment("", 100); !errors.Is(err, impl.ErrInvalidPayment) {
		t.Fatalf("blank payment error = %v, want ErrInvalidPayment", err)
	}
	if _, err := g.RegisterPayment("p1", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := g.RegisterPayment("p1", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := g.RegisterPayment("p1", 100001); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("over limit amount error = %v, want ErrInvalidAmount", err)
	}
	payment := registerPayment(t, g, "p1", 100)
	if payment.Amount != 100 || payment.Refunded != 0 || payment.Reserved != 0 {
		t.Fatalf("registered payment = %+v, want 100 all free", payment)
	}
	if _, err := g.RegisterPayment("p1", 50); !errors.Is(err, impl.ErrPaymentExists) {
		t.Fatalf("duplicate payment error = %v, want ErrPaymentExists", err)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 100 {
		t.Fatalf("balance = %d, %v; want 100, nil", balance, err)
	}
	if _, err := g.RefundableBalance("missing"); !errors.Is(err, impl.ErrPaymentNotFound) {
		t.Fatalf("unknown balance error = %v, want ErrPaymentNotFound", err)
	}
}

func TestSubmitRefundValidation(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)

	if _, err := g.SubmitRefund(impl.RefundSpec{PaymentID: "p1", Amount: 10, Reason: "x", Level: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", Amount: 10, Reason: "x", Level: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank payment error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p9", Amount: 10, Reason: "x", Level: 1}); !errors.Is(err, impl.ErrPaymentNotFound) {
		t.Fatalf("unknown payment error = %v, want ErrPaymentNotFound", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p1", Amount: 0, Reason: "x", Level: 1}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p1", Amount: 200001, Reason: "x", Level: 1}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("over limit amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p1", Amount: 10, Level: 1}); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("blank reason error = %v, want ErrReasonRequired", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p1", Amount: 10, Reason: "x", Level: 0}); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("level zero error = %v, want ErrInvalidLevel", err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p1", Amount: 10, Reason: "x", Level: 4}); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("level over max error = %v, want ErrInvalidLevel", err)
	}
	req := submitRefund(t, g, "r1", "p1", 10, 1, "alice")
	if req.State != impl.RefundRequested || len(req.Approvals) != 0 {
		t.Fatalf("submitted request = %+v, want requested without approvals", req)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r1", PaymentID: "p1", Amount: 10, Reason: "x", Level: 1}); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
}

func TestSubmitRespectsReservedBalance(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")

	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after approval = %d, %v; want 40", balance, err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r2", PaymentID: "p1", Amount: 50, Reason: "second", Level: 1, Applicant: "alice"}); !errors.Is(err, impl.ErrInsufficientRefundable) {
		t.Fatalf("over reservation submit error = %v, want ErrInsufficientRefundable", err)
	}
	submitRefund(t, g, "r3", "p1", 30, 1, "alice")

	history := g.ListHistory("p1")
	if len(history) != 2 || history[0].ID != "r1" || history[1].ID != "r3" {
		t.Fatalf("history = %+v, want r1 then r3", history)
	}
	approveRefund(t, g, "r3", "bob")
	balance, err = g.RefundableBalance("p1")
	if err != nil || balance != 10 {
		t.Fatalf("balance after second approval = %d, %v; want 10", balance, err)
	}
}

func TestApproveReservesBalance(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")

	approved := approveRefund(t, g, "r1", "bob")
	if approved.State != impl.RefundApproved {
		t.Fatalf("approved state = %q, want approved", approved.State)
	}
	if len(approved.Approvals) != 1 || approved.Approvals[0] != "bob" {
		t.Fatalf("approvals = %v, want [bob]", approved.Approvals)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after approval = %d, %v; want 40", balance, err)
	}
	if _, err := g.Approve("r1", "carol"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second approval error = %v, want ErrStateConflict", err)
	}
	balance, err = g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after rejected approval = %d, %v; want 40", balance, err)
	}
}

func TestApprovalLevelsReserveOnFinal(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 2, "alice")

	first := approveRefund(t, g, "r1", "bob")
	if first.State != impl.RefundRequested || len(first.Approvals) != 1 {
		t.Fatalf("first level = %+v, want still requested with one approval", first)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 100 {
		t.Fatalf("balance after first level = %d, %v; want 100", balance, err)
	}
	if _, err := g.Approve("r1", "bob"); !errors.Is(err, impl.ErrDuplicateApprover) {
		t.Fatalf("duplicate approver error = %v, want ErrDuplicateApprover", err)
	}
	final := approveRefund(t, g, "r1", "carol")
	if final.State != impl.RefundApproved || len(final.Approvals) != 2 {
		t.Fatalf("final approval = %+v, want approved with two approvals", final)
	}
	balance, err = g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after final approval = %d, %v; want 40", balance, err)
	}
}

func TestSelfApprovalRejected(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")

	if _, err := g.Approve("r1", "alice"); !errors.Is(err, impl.ErrSelfApproval) {
		t.Fatalf("self approval error = %v, want ErrSelfApproval", err)
	}
	if reqs := g.ListHistory("p1"); len(reqs) != 1 || reqs[0].State != impl.RefundRequested || len(reqs[0].Approvals) != 0 {
		t.Fatalf("requests after self approval = %+v, want requested without approvals", reqs)
	}
	if _, err := g.Approve("r1", ""); !errors.Is(err, impl.ErrInvalidApprover) {
		t.Fatalf("blank approver error = %v, want ErrInvalidApprover", err)
	}
	approved := approveRefund(t, g, "r1", "bob")
	if approved.State != impl.RefundApproved {
		t.Fatalf("approved state = %q, want approved", approved.State)
	}
}

func TestFinalApprovalInsufficientBalance(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 40, 1, "alice")
	submitRefund(t, g, "r2", "p1", 40, 1, "alice")
	submitRefund(t, g, "r3", "p1", 40, 1, "alice")
	approveRefund(t, g, "r1", "bob")
	approveRefund(t, g, "r2", "bob")

	if _, err := g.Approve("r3", "bob"); !errors.Is(err, impl.ErrInsufficientRefundable) {
		t.Fatalf("overdrawn final approval error = %v, want ErrInsufficientRefundable", err)
	}
	history := g.ListHistory("p1")
	if len(history) != 3 || history[2].State != impl.RefundRequested || len(history[2].Approvals) != 0 {
		t.Fatalf("third request after failed approval = %+v, want requested without approvals", history)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 20 {
		t.Fatalf("balance after failed approval = %d, %v; want 20", balance, err)
	}
}

func TestExecuteRequiresApproval(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")

	if _, err := g.ExecuteRefund("r1"); !errors.Is(err, impl.ErrNotApproved) {
		t.Fatalf("execute before approval error = %v, want ErrNotApproved", err)
	}
	approveRefund(t, g, "r1", "bob")
	processing, err := g.ExecuteRefund("r1")
	if err != nil {
		t.Fatalf("ExecuteRefund failed: %v", err)
	}
	if processing.State != impl.RefundProcessing || processing.ChannelAttempts != 1 || processing.ChannelRef == "" {
		t.Fatalf("processing request = %+v, want processing with first attempt", processing)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance while processing = %d, %v; want 40", balance, err)
	}
	if _, err := g.ExecuteRefund("r1"); !errors.Is(err, impl.ErrChannelPending) {
		t.Fatalf("second dispatch error = %v, want ErrChannelPending", err)
	}
	reqs := g.ListHistory("p1")
	if len(reqs) != 1 || reqs[0].ChannelAttempts != 1 {
		t.Fatalf("attempts after pending re-execute = %+v, want one", reqs)
	}
	result, err := g.QueryChannel("r1")
	if err != nil || result.Status != impl.ChannelPending {
		t.Fatalf("channel query = %+v, %v; want pending", result, err)
	}
}

func TestChannelSuccessBookedOnce(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")
	if _, err := g.ExecuteRefund("r1"); err != nil {
		t.Fatalf("ExecuteRefund failed: %v", err)
	}

	settled, err := g.ReportChannelResult("r1", true, "gw-1")
	if err != nil {
		t.Fatalf("ReportChannelResult(success) failed: %v", err)
	}
	if settled.State != impl.RefundRefunded || settled.ChannelRef != "gw-1" {
		t.Fatalf("settled request = %+v, want refunded gw-1", settled)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after success = %d, %v; want 40", balance, err)
	}
	again, err := g.ReportChannelResult("r1", true, "gw-2")
	if err != nil {
		t.Fatalf("duplicate success callback failed: %v", err)
	}
	if again.State != impl.RefundRefunded || again.ChannelRef != "gw-1" {
		t.Fatalf("duplicate callback request = %+v, want unchanged refund", again)
	}
	balance, err = g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after duplicate callback = %d, %v; want 40", balance, err)
	}
	result, err := g.QueryChannel("r1")
	if err != nil || result.Status != impl.ChannelSucceeded {
		t.Fatalf("channel query after success = %+v, %v; want succeeded", result, err)
	}
}

func TestChannelFailureReleasesReservation(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")
	if _, err := g.ExecuteRefund("r1"); err != nil {
		t.Fatalf("ExecuteRefund failed: %v", err)
	}

	failed, err := g.ReportChannelResult("r1", false, "declined")
	if err != nil {
		t.Fatalf("ReportChannelResult(failure) failed: %v", err)
	}
	if failed.State != impl.RefundFailed || failed.FailureReason != "declined" {
		t.Fatalf("failed request = %+v, want failed with declined reason", failed)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 100 {
		t.Fatalf("balance after failure = %d, %v; want 100", balance, err)
	}
	again, err := g.ReportChannelResult("r1", false, "declined")
	if err != nil || again.State != impl.RefundFailed {
		t.Fatalf("duplicate failure callback = %+v, %v; want failed", again, err)
	}
	retry, err := g.ExecuteRefund("r1")
	if err != nil {
		t.Fatalf("retry ExecuteRefund failed: %v", err)
	}
	if retry.State != impl.RefundProcessing || retry.ChannelAttempts != 2 {
		t.Fatalf("retried request = %+v, want processing attempt 2", retry)
	}
	settled, err := g.ReportChannelResult("r1", true, "gw-2")
	if err != nil {
		t.Fatalf("retry success failed: %v", err)
	}
	if settled.State != impl.RefundRefunded {
		t.Fatalf("retry settled state = %q, want refunded", settled.State)
	}
	balance, err = g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after retry success = %d, %v; want 40", balance, err)
	}
}

func TestReleaseReservation(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")

	if _, err := g.ReleaseReservation("r1", ""); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("blank release reason error = %v, want ErrReasonRequired", err)
	}
	if balance, err := g.RefundableBalance("p1"); err != nil || balance != 40 {
		t.Fatalf("balance after rejected release = %d, %v; want 40", balance, err)
	}
	released, err := g.ReleaseReservation("r1", "operator cancelled")
	if err != nil {
		t.Fatalf("ReleaseReservation failed: %v", err)
	}
	if released.State != impl.RefundFailed || released.FailureReason != "operator cancelled" {
		t.Fatalf("released request = %+v, want failed with reason", released)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 100 {
		t.Fatalf("balance after release = %d, %v; want 100", balance, err)
	}
	if _, err := g.ReleaseReservation("r1", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second release error = %v, want ErrStateConflict", err)
	}
	submitRefund(t, g, "r2", "p1", 10, 1, "alice")
	if _, err := g.ReleaseReservation("r2", "not approved"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("release unapproved error = %v, want ErrStateConflict", err)
	}
}

func TestRejectRequestLifecycle(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")

	rejected, err := g.Reject("r1", "bob", "policy violation")
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.State != impl.RefundRejected || rejected.FailureReason != "policy violation" {
		t.Fatalf("rejected request = %+v, want rejected with reason", rejected)
	}
	if balance, err := g.RefundableBalance("p1"); err != nil || balance != 100 {
		t.Fatalf("balance after reject = %d, %v; want 100", balance, err)
	}
	if _, err := g.Reject("r1", "bob", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second reject error = %v, want ErrStateConflict", err)
	}
	submitRefund(t, g, "r2", "p1", 10, 1, "alice")
	if _, err := g.Reject("r2", "bob", ""); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("blank reject reason error = %v, want ErrReasonRequired", err)
	}
	if reqs := g.ListHistory("p1"); reqs[1].State != impl.RefundRequested {
		t.Fatalf("request after blank reject = %+v, want requested", reqs[1])
	}
	approveRefund(t, g, "r2", "bob")
	if _, err := g.Reject("r2", "bob", "too late"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("reject approved error = %v, want ErrStateConflict", err)
	}
	if _, err := g.ExecuteRefund("r1"); !errors.Is(err, impl.ErrNotApproved) {
		t.Fatalf("execute rejected error = %v, want ErrNotApproved", err)
	}
}

func TestPartialRefundsAccumulate(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)

	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")
	if _, err := g.ExecuteRefund("r1"); err != nil {
		t.Fatalf("first ExecuteRefund failed: %v", err)
	}
	if _, err := g.ReportChannelResult("r1", true, "gw-1"); err != nil {
		t.Fatalf("first settle failed: %v", err)
	}
	submitRefund(t, g, "r2", "p1", 30, 1, "alice")
	approveRefund(t, g, "r2", "bob")
	if _, err := g.ExecuteRefund("r2"); err != nil {
		t.Fatalf("second ExecuteRefund failed: %v", err)
	}
	if _, err := g.ReportChannelResult("r2", true, "gw-2"); err != nil {
		t.Fatalf("second settle failed: %v", err)
	}

	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 10 {
		t.Fatalf("balance after two refunds = %d, %v; want 10", balance, err)
	}
	if _, err := g.SubmitRefund(impl.RefundSpec{RequestID: "r3", PaymentID: "p1", Amount: 20, Reason: "too much", Level: 1, Applicant: "alice"}); !errors.Is(err, impl.ErrInsufficientRefundable) {
		t.Fatalf("over remaining balance error = %v, want ErrInsufficientRefundable", err)
	}
	submitRefund(t, g, "r4", "p1", 9, 1, "alice")
	if history := g.ListHistory("p1"); len(history) != 3 || history[2].ID != "r4" {
		t.Fatalf("history after partial refunds = %+v, want r1, r2, r4", history)
	}
}

func TestExecuteRefundedIsRejected(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 100)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")
	if _, err := g.ExecuteRefund("r1"); err != nil {
		t.Fatalf("ExecuteRefund failed: %v", err)
	}
	if _, err := g.ReportChannelResult("r1", true, "gw-1"); err != nil {
		t.Fatalf("ReportChannelResult failed: %v", err)
	}

	if _, err := g.ExecuteRefund("r1"); !errors.Is(err, impl.ErrAlreadyRefunded) {
		t.Fatalf("execute refunded error = %v, want ErrAlreadyRefunded", err)
	}
	balance, err := g.RefundableBalance("p1")
	if err != nil || balance != 40 {
		t.Fatalf("balance after duplicate execute = %d, %v; want 40", balance, err)
	}
	if reqs := g.ListHistory("p1"); len(reqs) != 1 || reqs[0].ChannelAttempts != 1 {
		t.Fatalf("attempts after duplicate execute = %+v, want one", reqs)
	}
}

func TestSnapshotRestoreRefundBook(t *testing.T) {
	g := newRefundApproval()
	g.SetNow(refundBaseTime)
	registerPayment(t, g, "p1", 200)
	submitRefund(t, g, "r1", "p1", 60, 1, "alice")
	approveRefund(t, g, "r1", "bob")
	submitRefund(t, g, "r2", "p1", 50, 1, "alice")
	approveRefund(t, g, "r2", "bob")
	if _, err := g.ExecuteRefund("r2"); err != nil {
		t.Fatalf("ExecuteRefund(r2) failed: %v", err)
	}
	submitRefund(t, g, "r3", "p1", 40, 1, "alice")
	approveRefund(t, g, "r3", "bob")
	if _, err := g.ExecuteRefund("r3"); err != nil {
		t.Fatalf("ExecuteRefund(r3) failed: %v", err)
	}
	if _, err := g.ReportChannelResult("r3", true, "gw-3"); err != nil {
		t.Fatalf("settle r3 failed: %v", err)
	}
	submitRefund(t, g, "r4", "p1", 20, 1, "alice")

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRefundApproval()
	restored.SetNow(refundBaseTime.Add(5 * time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	balance, err := restored.RefundableBalance("p1")
	if err != nil || balance != 50 {
		t.Fatalf("restored balance = %d, %v; want 50", balance, err)
	}
	history := restored.ListHistory("p1")
	if len(history) != 4 {
		t.Fatalf("restored history count = %d, want 4", len(history))
	}
	if history[0].State != impl.RefundApproved || history[1].State != impl.RefundProcessing || history[2].State != impl.RefundRefunded || history[3].State != impl.RefundRequested {
		t.Fatalf("restored states = %s, %s, %s, %s; want approved, processing, refunded, requested",
			history[0].State, history[1].State, history[2].State, history[3].State)
	}
	if history[1].ChannelAttempts != 1 {
		t.Fatalf("restored processing attempts = %d, want 1", history[1].ChannelAttempts)
	}

	if err := restored.Restore([]byte(`{"payments":[{"id":"p1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.ListHistory("p1")); got != 4 {
		t.Fatalf("history after malformed restore = %d, want 4", got)
	}

	restored.SetNow(refundBaseTime.Add(time.Minute))
	settled, err := restored.ReportChannelResult("r2", true, "gw-r2")
	if err != nil {
		t.Fatalf("ReportChannelResult(r2) after restore failed: %v", err)
	}
	if settled.State != impl.RefundRefunded || settled.ChannelAttempts != 1 {
		t.Fatalf("restored processing request = %+v, want refunded after callback", settled)
	}
	balance, err = restored.RefundableBalance("p1")
	if err != nil || balance != 50 {
		t.Fatalf("balance after restored settle = %d, %v; want 50", balance, err)
	}
}
