package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidCase        = errors.New("invalid return case")
	ErrCaseExists         = errors.New("return case already exists")
	ErrCaseNotFound       = errors.New("return case not found")
	ErrCaseLimit          = errors.New("return case limit reached")
	ErrInvalidLine        = errors.New("invalid return line")
	ErrDuplicateLine      = errors.New("return line already exists")
	ErrLineLimit          = errors.New("return line limit reached")
	ErrInvalidQuantity    = errors.New("invalid quantity")
	ErrStateConflict      = errors.New("case state conflict")
	ErrCaseClosed         = errors.New("return case already closed")
	ErrInvalidParcel      = errors.New("invalid parcel id")
	ErrParcelConflict     = errors.New("parcel already received with different lines")
	ErrNotReceived        = errors.New("line not received")
	ErrNotInspected       = errors.New("line not inspected")
	ErrAlreadyInspected   = errors.New("line already inspected")
	ErrAlreadyDisposed    = errors.New("line already disposed")
	ErrInvalidInspection  = errors.New("invalid inspection result")
	ErrInvalidDisposition = errors.New("invalid disposition")
	ErrNotRestockable     = errors.New("line is not restockable")
	ErrOpenLines          = errors.New("case still has open lines")
	ErrBadSnapshot        = errors.New("malformed intake snapshot")
)

// Return case states.
const (
	CaseStateAuthorized = "authorized"
	CaseStateInTransit  = "in_transit"
	CaseStateArrived    = "arrived"
	CaseStateInspecting = "inspecting"
	CaseStateDisposed   = "disposed"
	CaseStateClosed     = "closed"
)

// Inspection results.
const (
	InspectionPass = "pass"
	InspectionFail = "fail"
)

// Dispositions applied per return line.
const (
	DispositionRestock = "restock"
	DispositionIsolate = "isolate"
	DispositionScrap   = "scrap"
)

// IntakeConfig carries the hard budgets of the intake desk.
type IntakeConfig struct {
	MaxCases         int
	MaxLinesPerCase  int
	MaxAuthorizedQty int
}

// AuthorizedLine is one RMA authorized line and its running quantities.
type AuthorizedLine struct {
	LineID        string
	SKU           string
	AuthorizedQty int
	ReceivedQty   int
	ExceptionQty  int
	InspectResult string
	Disposition   string
	Disposed      bool
}

// ReturnAuthorization is the RMA submitted by the merchant.
type ReturnAuthorization struct {
	CaseID  string
	OrderID string
	Lines   []AuthorizedLine
}

// ReturnCase is the state view of one return case.
type ReturnCase struct {
	CaseID    string
	OrderID   string
	State     string
	Lines     []AuthorizedLine
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ParcelLine is one scanned line of an inbound return parcel.
type ParcelLine struct {
	CaseID   string
	LineID   string
	SKU      string
	Quantity int
	Batch    string
}

// ParcelLineResult is the per-line outcome of a receipt.
type ParcelLineResult struct {
	CaseID      string
	LineID      string
	SKU         string
	Quantity    int
	Accepted    int
	Excess      int
	Quarantined bool
	Reason      string
}

// ParcelReceipt is the idempotent receipt of one parcel.
type ParcelReceipt struct {
	ParcelID   string
	Lines      []ParcelLineResult
	ReceivedAt time.Time
	Duplicate  bool
}

// ParcelGroup is one case group produced by splitting a mixed parcel.
type ParcelGroup struct {
	CaseID     string
	Lines      []ParcelLine
	Authorized bool
}

// Balance is the shared ledger of received return goods.
type Balance struct {
	AvailableQty    int
	QuarantineQty   int
	ScrappedQty     int
	ReceivedQty     int
	OverReceivedQty int
	UnauthorizedQty int
}

// FulfillReturnIntake owns return authorization, receipt and disposition.
type FulfillReturnIntake struct {
	cfg IntakeConfig
}

// NewFulfillReturnIntake builds an empty intake desk with the given budgets.
func NewFulfillReturnIntake(cfg IntakeConfig) *FulfillReturnIntake {
	return &FulfillReturnIntake{cfg: cfg}
}

// Config returns the budgets the intake desk was built with.
func (f *FulfillReturnIntake) Config() IntakeConfig {
	return f.cfg
}

// SetNow moves the intake clock used for case timestamps.
func (f *FulfillReturnIntake) SetNow(now time.Time) {
}

// AuthorizeReturn registers an RMA and its authorized lines.
func (f *FulfillReturnIntake) AuthorizeReturn(spec ReturnAuthorization) (ReturnCase, error) {
	return ReturnCase{}, errNotImplemented
}

// StartTransit moves an authorized case onto the return lane.
func (f *FulfillReturnIntake) StartTransit(caseID string) (ReturnCase, error) {
	return ReturnCase{}, errNotImplemented
}

// ReceiveParcel writes off one inbound parcel line by line.
func (f *FulfillReturnIntake) ReceiveParcel(parcelID string, lines []ParcelLine) (ParcelReceipt, error) {
	return ParcelReceipt{}, errNotImplemented
}

// SplitMixedParcel groups scanned lines by return case.
func (f *FulfillReturnIntake) SplitMixedParcel(parcelID string, lines []ParcelLine) ([]ParcelGroup, error) {
	return nil, errNotImplemented
}

// InspectLine records the quality result of one received line.
func (f *FulfillReturnIntake) InspectLine(caseID, lineID, result string) (AuthorizedLine, error) {
	return AuthorizedLine{}, errNotImplemented
}

// DisposeLine applies a disposition to one inspected line.
func (f *FulfillReturnIntake) DisposeLine(caseID, lineID, disposition string) (AuthorizedLine, error) {
	return AuthorizedLine{}, errNotImplemented
}

// AdjustAuthorization lowers or raises the authorized quantity of one line.
func (f *FulfillReturnIntake) AdjustAuthorization(caseID, lineID string, authorizedQty int) (AuthorizedLine, error) {
	return AuthorizedLine{}, errNotImplemented
}

// CloseCase closes a case once every received line is disposed.
func (f *FulfillReturnIntake) CloseCase(caseID string) (ReturnCase, error) {
	return ReturnCase{}, errNotImplemented
}

// GetBalance returns the shared return ledger.
func (f *FulfillReturnIntake) GetBalance() Balance {
	return Balance{}
}

// CaseState returns a copy of the return case.
func (f *FulfillReturnIntake) CaseState(caseID string) (ReturnCase, bool) {
	return ReturnCase{}, false
}

// Snapshot serialises the intake desk content for recovery.
func (f *FulfillReturnIntake) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the intake desk content with a snapshot payload.
func (f *FulfillReturnIntake) Restore(data []byte) error {
	return errNotImplemented
}
