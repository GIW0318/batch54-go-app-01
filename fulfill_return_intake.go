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

// Snapshot framing so a payload from another desk version is rejected.
const (
	snapshotFormat  = "gsb/batch54-go-app-fulfill-05/fulfill_return_intake"
	snapshotVersion = 1

	reasonUnknownCase  = "parcel line references an unknown return case"
	reasonUnknownLine  = "parcel line does not match an authorized RMA line"
	reasonOverReceived = "received quantity exceeds the authorized remainder"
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

// lineState is the mutable internal record behind an AuthorizedLine view.
//
// authAvailable and authQuarantine attribute the current authorized quantity
// (AuthorizedLine.ReceivedQty after any adjustment) to the two live ledger
// buckets. Exception quantities (over-receipts and adjustment reclassifications)
// live only in the balance counters and are never replenished.
type lineState struct {
	line           AuthorizedLine
	received       bool
	authAvailable  int
	authQuarantine int
	batches        []string
}

// caseState is the mutable internal record behind a ReturnCase view.
type caseState struct {
	id        string
	orderID   string
	state     string
	createdAt time.Time
	updatedAt time.Time
	lines     []*lineState
	lineIndex map[string]*lineState
}

// parcelEntry keeps one scanned row together with its per-line outcome.
type parcelEntry struct {
	line   ParcelLine
	result ParcelLineResult
}

// parcelRecord is the idempotency record of one received parcel.
type parcelRecord struct {
	parcelID    string
	fingerprint string
	receivedAt  time.Time
	entries     []parcelEntry
	receipt     ParcelReceipt
}

// FulfillReturnIntake owns return authorization, receipt and disposition.
//
// Every mutating operation runs inside f.mu, so a receipt, inspection,
// disposition, adjustment or close is applied as one critical section and
// concurrent readers never observe a half-updated balance.
type FulfillReturnIntake struct {
	cfg     IntakeConfig
	mu      sync.Mutex
	now     time.Time
	cases   map[string]*caseState
	caseOrd []string
	parcels map[string]*parcelRecord
	balance Balance
}

// NewFulfillReturnIntake builds an empty intake desk with the given budgets.
func NewFulfillReturnIntake(cfg IntakeConfig) *FulfillReturnIntake {
	return &FulfillReturnIntake{
		cfg:     cfg,
		cases:   make(map[string]*caseState),
		parcels: make(map[string]*parcelRecord),
	}
}

// Config returns the budgets the intake desk was built with.
func (f *FulfillReturnIntake) Config() IntakeConfig {
	return f.cfg
}

// SetNow moves the intake clock used for case timestamps.
func (f *FulfillReturnIntake) SetNow(now time.Time) {
	f.mu.Lock()
	f.now = now
	f.mu.Unlock()
}

func (f *FulfillReturnIntake) clockLocked() time.Time {
	if !f.now.IsZero() {
		return f.now
	}
	return time.Now()
}

func (f *FulfillReturnIntake) maxCasesLocked() int {
	if f.cfg.MaxCases > 0 {
		return f.cfg.MaxCases
	}
	return 1 << 30
}

func (f *FulfillReturnIntake) maxLinesLocked() int {
	if f.cfg.MaxLinesPerCase > 0 {
		return f.cfg.MaxLinesPerCase
	}
	return 1 << 30
}

func (f *FulfillReturnIntake) maxQtyLocked() int {
	if f.cfg.MaxAuthorizedQty > 0 {
		return f.cfg.MaxAuthorizedQty
	}
	return 1 << 30
}

func (f *FulfillReturnIntake) ensureMapsLocked() {
	if f.cases == nil {
		f.cases = make(map[string]*caseState)
	}
	if f.parcels == nil {
		f.parcels = make(map[string]*parcelRecord)
	}
}

func trimID(id string) string {
	return strings.TrimSpace(id)
}

func caseView(record *caseState) ReturnCase {
	lines := make([]AuthorizedLine, 0, len(record.lines))
	for _, lineRecord := range record.lines {
		lines = append(lines, lineRecord.line)
	}
	return ReturnCase{
		CaseID:    record.id,
		OrderID:   record.orderID,
		State:     record.state,
		Lines:     lines,
		CreatedAt: record.createdAt,
		UpdatedAt: record.updatedAt,
	}
}

func validCaseState(state string) bool {
	switch state {
	case CaseStateAuthorized, CaseStateInTransit, CaseStateArrived,
		CaseStateInspecting, CaseStateDisposed, CaseStateClosed:
		return true
	default:
		return false
	}
}

func validInspectionResult(result string) bool {
	return result == InspectionPass || result == InspectionFail
}

func validDisposition(disposition string) bool {
	switch disposition {
	case DispositionRestock, DispositionIsolate, DispositionScrap:
		return true
	default:
		return false
	}
}

// parcelFingerprint captures the idempotency identity of a parcel payload:
// the multiset of case/line pairs and quantities. Scan order does not matter
// for identity because write-off is deterministic by line id; batch and SKU
// are recorded but do not participate in the identity.
func parcelFingerprint(lines []ParcelLine) string {
	tokens := make([]string, 0, len(lines))
	for _, line := range lines {
		tokens = append(tokens, fmt.Sprintf("%s|%s|%d", trimID(line.CaseID), trimID(line.LineID), line.Quantity))
	}
	sort.Strings(tokens)
	return strings.Join(tokens, ";")
}

// AuthorizeReturn registers an RMA and its authorized lines.
func (f *FulfillReturnIntake) AuthorizeReturn(spec ReturnAuthorization) (ReturnCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	caseID := trimID(spec.CaseID)
	if caseID == "" {
		return ReturnCase{}, ErrInvalidCase
	}
	if _, exists := f.cases[caseID]; exists {
		return ReturnCase{}, ErrCaseExists
	}
	if len(f.cases) >= f.maxCasesLocked() {
		return ReturnCase{}, ErrCaseLimit
	}
	if len(spec.Lines) == 0 {
		return ReturnCase{}, ErrInvalidLine
	}

	authorized := make([]AuthorizedLine, 0, len(spec.Lines))
	seenLines := make(map[string]struct{}, len(spec.Lines))
	for _, input := range spec.Lines {
		lineID := trimID(input.LineID)
		if lineID == "" {
			return ReturnCase{}, ErrInvalidLine
		}
		if _, duplicate := seenLines[lineID]; duplicate {
			return ReturnCase{}, ErrDuplicateLine
		}
		seenLines[lineID] = struct{}{}
		if input.AuthorizedQty <= 0 {
			return ReturnCase{}, ErrInvalidQuantity
		}
		if input.AuthorizedQty > f.maxQtyLocked() {
			return ReturnCase{}, ErrInvalidQuantity
		}
		authorized = append(authorized, AuthorizedLine{
			LineID:        lineID,
			SKU:           input.SKU,
			AuthorizedQty: input.AuthorizedQty,
		})
	}
	if len(authorized) > f.maxLinesLocked() {
		return ReturnCase{}, ErrLineLimit
	}

	now := f.clockLocked()
	record := &caseState{
		id:        caseID,
		orderID:   trimID(spec.OrderID),
		state:     CaseStateAuthorized,
		createdAt: now,
		updatedAt: now,
		lineIndex: make(map[string]*lineState, len(authorized)),
	}
	for _, line := range authorized {
		lineRecord := &lineState{line: line}
		record.lines = append(record.lines, lineRecord)
		record.lineIndex[line.LineID] = lineRecord
	}
	f.cases[caseID] = record
	f.caseOrd = append(f.caseOrd, caseID)
	return caseView(record), nil
}

// StartTransit moves an authorized case onto the return lane.
func (f *FulfillReturnIntake) StartTransit(caseID string) (ReturnCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, ok := f.cases[trimID(caseID)]
	if !ok {
		return ReturnCase{}, ErrCaseNotFound
	}
	if record.state != CaseStateAuthorized {
		return ReturnCase{}, ErrStateConflict
	}
	record.state = CaseStateInTransit
	record.updatedAt = f.clockLocked()
	return caseView(record), nil
}

type receiveWork struct {
	index int
	line  ParcelLine
}

// ReceiveParcel writes off one inbound parcel line by line.
func (f *FulfillReturnIntake) ReceiveParcel(parcelID string, lines []ParcelLine) (ParcelReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	pid := trimID(parcelID)
	if pid == "" {
		return ParcelReceipt{}, ErrInvalidParcel
	}
	if len(lines) == 0 {
		return ParcelReceipt{}, ErrInvalidLine
	}

	normalized := make([]ParcelLine, len(lines))
	for index, line := range lines {
		if line.Quantity <= 0 {
			return ParcelReceipt{}, ErrInvalidQuantity
		}
		normalized[index] = ParcelLine{
			CaseID:   trimID(line.CaseID),
			LineID:   trimID(line.LineID),
			SKU:      line.SKU,
			Quantity: line.Quantity,
			Batch:    line.Batch,
		}
	}

	fingerprint := parcelFingerprint(normalized)
	if existing, ok := f.parcels[pid]; ok {
		if existing.fingerprint != fingerprint {
			return ParcelReceipt{}, ErrParcelConflict
		}
		duplicate := existing.receipt
		duplicate.Duplicate = true
		duplicate.Lines = append([]ParcelLineResult(nil), existing.receipt.Lines...)
		return duplicate, nil
	}

	// Validate every referenced known case before touching the ledger so a
	// rejected parcel leaves no partial write-off behind.
	affected := make(map[string]*caseState)
	for _, line := range normalized {
		record, known := f.cases[line.CaseID]
		if !known {
			continue
		}
		switch record.state {
		case CaseStateClosed:
			return ParcelReceipt{}, ErrCaseClosed
		case CaseStateAuthorized:
			return ParcelReceipt{}, ErrStateConflict
		}
		affected[record.id] = record
	}

	// Deterministic write-off order: case, then RMA line id ascending, with
	// scan order as the stable tie-break for repeated batch rows.
	work := make([]receiveWork, 0, len(normalized))
	for index, line := range normalized {
		work = append(work, receiveWork{index: index, line: line})
	}
	sort.SliceStable(work, func(i, j int) bool {
		left, right := work[i].line, work[j].line
		if left.CaseID != right.CaseID {
			return left.CaseID < right.CaseID
		}
		if left.LineID != right.LineID {
			return left.LineID < right.LineID
		}
		return work[i].index < work[j].index
	})

	results := make([]ParcelLineResult, len(normalized))
	entries := make([]parcelEntry, len(normalized))
	now := f.clockLocked()

	for _, item := range work {
		line := item.line
		result := ParcelLineResult{
			CaseID:   line.CaseID,
			LineID:   line.LineID,
			SKU:      line.SKU,
			Quantity: line.Quantity,
		}

		var caseRecord *caseState
		if record, ok := f.cases[line.CaseID]; ok {
			caseRecord = record
		}
		var lineRecord *lineState
		if caseRecord != nil {
			lineRecord = caseRecord.lineIndex[line.LineID]
		}

		if lineRecord == nil {
			// Unknown case or unknown authorized line: the whole row is
			// quarantined as unauthorized and never reaches available stock.
			result.Excess = line.Quantity
			result.Quarantined = true
			if caseRecord == nil {
				result.Reason = reasonUnknownCase
			} else {
				result.Reason = reasonUnknownLine
			}
			f.balance.QuarantineQty += line.Quantity
			f.balance.UnauthorizedQty += line.Quantity
		} else {
			if result.SKU == "" {
				result.SKU = lineRecord.line.SKU
			}
			remaining := lineRecord.line.AuthorizedQty - lineRecord.line.ReceivedQty
			accepted := line.Quantity
			if accepted > remaining {
				accepted = remaining
			}
			if accepted < 0 {
				accepted = 0
			}
			excess := line.Quantity - accepted

			if accepted > 0 {
				lineRecord.line.ReceivedQty += accepted
				lineRecord.received = true
				lineRecord.authAvailable += accepted
				f.balance.AvailableQty += accepted
				f.balance.ReceivedQty += accepted
			}
			if excess > 0 {
				// Over-received quantity is segregated and counted separately;
				// it is never added back to available stock.
				lineRecord.line.ExceptionQty += excess
				lineRecord.batches = append(lineRecord.batches, line.Batch)
				f.balance.QuarantineQty += excess
				f.balance.OverReceivedQty += excess
			}
			result.Accepted = accepted
			result.Excess = excess
			if excess > 0 {
				result.Quarantined = true
				result.Reason = reasonOverReceived
			}
		}

		results[item.index] = result
		entries[item.index] = parcelEntry{line: line, result: result}
	}

	for _, caseRecord := range affected {
		caseRecord.updatedAt = now
		if caseRecord.state == CaseStateInTransit || caseRecord.state == CaseStateDisposed {
			caseRecord.state = CaseStateArrived
		}
	}

	receipt := ParcelReceipt{
		ParcelID:   pid,
		Lines:      results,
		ReceivedAt: now,
		Duplicate:  false,
	}
	f.parcels[pid] = &parcelRecord{
		parcelID:    pid,
		fingerprint: fingerprint,
		receivedAt:  now,
		entries:     entries,
		receipt:     receipt,
	}
	return receipt, nil
}

// SplitMixedParcel groups scanned lines by return case while preserving the
// first-appearance order of both groups and rows inside each group.
func (f *FulfillReturnIntake) SplitMixedParcel(parcelID string, lines []ParcelLine) ([]ParcelGroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if trimID(parcelID) == "" {
		return nil, ErrInvalidParcel
	}
	if len(lines) == 0 {
		return nil, ErrInvalidLine
	}

	groupOrder := make([]string, 0)
	groups := make(map[string]*ParcelGroup)
	for _, line := range lines {
		caseID := trimID(line.CaseID)
		group, exists := groups[caseID]
		if !exists {
			group = &ParcelGroup{CaseID: caseID, Authorized: true}
			groups[caseID] = group
			groupOrder = append(groupOrder, caseID)
		}
		group.Lines = append(group.Lines, line)
	}

	result := make([]ParcelGroup, 0, len(groupOrder))
	for _, caseID := range groupOrder {
		group := groups[caseID]
		caseRecord, known := f.cases[caseID]
		if !known {
			group.Authorized = false
		} else {
			for _, line := range group.Lines {
				if caseRecord.lineIndex[trimID(line.LineID)] == nil {
					group.Authorized = false
					break
				}
			}
		}
		result = append(result, *group)
	}
	return result, nil
}

// InspectLine records the quality result of one received line.
func (f *FulfillReturnIntake) InspectLine(caseID, lineID, result string) (AuthorizedLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	caseRecord, ok := f.cases[trimID(caseID)]
	if !ok {
		return AuthorizedLine{}, ErrCaseNotFound
	}
	if caseRecord.state == CaseStateClosed {
		return AuthorizedLine{}, ErrCaseClosed
	}
	lineRecord := caseRecord.lineIndex[trimID(lineID)]
	if lineRecord == nil {
		return AuthorizedLine{}, ErrInvalidLine
	}
	if lineRecord.line.InspectResult != "" {
		return AuthorizedLine{}, ErrAlreadyInspected
	}
	if lineRecord.line.ReceivedQty <= 0 {
		return AuthorizedLine{}, ErrNotReceived
	}
	if !validInspectionResult(result) {
		return AuthorizedLine{}, ErrInvalidInspection
	}

	lineRecord.line.InspectResult = result
	caseRecord.updatedAt = f.clockLocked()
	if result == InspectionFail && lineRecord.authAvailable > 0 {
		// Failed QC moves the authorized replenished quantity out of available
		// stock into quarantine while keeping the conclusion on the line.
		moved := lineRecord.authAvailable
		f.balance.AvailableQty -= moved
		f.balance.QuarantineQty += moved
		lineRecord.authAvailable = 0
		lineRecord.authQuarantine += moved
	}
	caseRecord.state = CaseStateInspecting
	return lineRecord.line, nil
}

// refreshCaseDisposedLocked flips the case to disposed once every received
// line carries a disposition conclusion.
func (f *FulfillReturnIntake) refreshCaseDisposedLocked(caseRecord *caseState) {
	for _, lineRecord := range caseRecord.lines {
		if lineRecord.line.ReceivedQty > 0 && !lineRecord.line.Disposed {
			return
		}
	}
	caseRecord.state = CaseStateDisposed
}

// DisposeLine applies a disposition to one inspected line.
func (f *FulfillReturnIntake) DisposeLine(caseID, lineID, disposition string) (AuthorizedLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	caseRecord, ok := f.cases[trimID(caseID)]
	if !ok {
		return AuthorizedLine{}, ErrCaseNotFound
	}
	if caseRecord.state == CaseStateClosed {
		return AuthorizedLine{}, ErrCaseClosed
	}
	lineRecord := caseRecord.lineIndex[trimID(lineID)]
	if lineRecord == nil {
		return AuthorizedLine{}, ErrInvalidLine
	}
	if lineRecord.line.Disposed {
		return AuthorizedLine{}, ErrAlreadyDisposed
	}
	if lineRecord.line.InspectResult == "" {
		return AuthorizedLine{}, ErrNotInspected
	}
	if !validDisposition(disposition) {
		return AuthorizedLine{}, ErrInvalidDisposition
	}
	if disposition == DispositionRestock && lineRecord.line.InspectResult != InspectionPass {
		return AuthorizedLine{}, ErrNotRestockable
	}

	authorizedQty := lineRecord.line.ReceivedQty
	switch disposition {
	case DispositionRestock:
		// Passed goods are already counted in available stock; restocking
		// keeps the available balance unchanged.
	case DispositionIsolate:
		moved := lineRecord.authAvailable
		if moved > 0 {
			f.balance.AvailableQty -= moved
			f.balance.QuarantineQty += moved
			lineRecord.authAvailable = 0
			lineRecord.authQuarantine += moved
		}
	case DispositionScrap:
		// Scrap deducts the settled authorized quantity from whichever live
		// bucket currently holds it and books it as scrapped.
		f.balance.AvailableQty -= lineRecord.authAvailable
		f.balance.QuarantineQty -= lineRecord.authQuarantine
		f.balance.ScrappedQty += authorizedQty
		lineRecord.authAvailable = 0
		lineRecord.authQuarantine = 0
	}

	lineRecord.line.Disposition = disposition
	lineRecord.line.Disposed = true
	caseRecord.updatedAt = f.clockLocked()
	f.refreshCaseDisposedLocked(caseRecord)
	return lineRecord.line, nil
}

// AdjustAuthorization lowers (or raises) the authorized quantity of one line.
func (f *FulfillReturnIntake) AdjustAuthorization(caseID, lineID string, authorizedQty int) (AuthorizedLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	caseRecord, ok := f.cases[trimID(caseID)]
	if !ok {
		return AuthorizedLine{}, ErrCaseNotFound
	}
	if caseRecord.state == CaseStateClosed {
		return AuthorizedLine{}, ErrCaseClosed
	}
	lineRecord := caseRecord.lineIndex[trimID(lineID)]
	if lineRecord == nil {
		return AuthorizedLine{}, ErrInvalidLine
	}
	if authorizedQty <= 0 {
		return AuthorizedLine{}, ErrInvalidQuantity
	}
	if authorizedQty > f.maxQtyLocked() {
		return AuthorizedLine{}, ErrInvalidQuantity
	}

	previousAuth := lineRecord.line.AuthorizedQty
	if authorizedQty < previousAuth {
		received := lineRecord.line.ReceivedQty
		if received > authorizedQty {
			// The already-received excess over the new cap is reclassified as
			// over-receipt: move it to quarantine and count it separately.
			excess := received - authorizedQty

			fromAvailable := excess
			if fromAvailable > lineRecord.authAvailable {
				fromAvailable = lineRecord.authAvailable
			}
			if fromAvailable > 0 {
				f.balance.AvailableQty -= fromAvailable
				f.balance.QuarantineQty += fromAvailable
				lineRecord.authAvailable -= fromAvailable
			}
			alreadyQuarantined := excess - fromAvailable
			if alreadyQuarantined > 0 {
				// These units already sit in the quarantine bucket because a
				// failed inspection moved them; only the attribution changes.
				lineRecord.authQuarantine -= alreadyQuarantined
			}

			f.balance.OverReceivedQty += excess
			lineRecord.line.ExceptionQty += excess
			lineRecord.line.ReceivedQty = authorizedQty
		}
		lineRecord.line.AuthorizedQty = authorizedQty
	} else {
		lineRecord.line.AuthorizedQty = authorizedQty
	}
	caseRecord.updatedAt = f.clockLocked()
	return lineRecord.line, nil
}

// CloseCase closes a case once every received line is disposed.
func (f *FulfillReturnIntake) CloseCase(caseID string) (ReturnCase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	caseRecord, ok := f.cases[trimID(caseID)]
	if !ok {
		return ReturnCase{}, ErrCaseNotFound
	}
	if caseRecord.state == CaseStateClosed {
		return caseView(caseRecord), nil
	}
	for _, lineRecord := range caseRecord.lines {
		if lineRecord.line.ReceivedQty > 0 && !lineRecord.line.Disposed {
			return ReturnCase{}, ErrOpenLines
		}
	}
	// Lines with no receipt stay "not arrived" and need no disposition.
	caseRecord.state = CaseStateClosed
	caseRecord.updatedAt = f.clockLocked()
	return caseView(caseRecord), nil
}

// GetBalance returns a consistent copy of the shared return ledger.
func (f *FulfillReturnIntake) GetBalance() Balance {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.balance
}

// CaseState returns a copy of the return case.
func (f *FulfillReturnIntake) CaseState(caseID string) (ReturnCase, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	caseRecord, ok := f.cases[trimID(caseID)]
	if !ok {
		return ReturnCase{}, false
	}
	return caseView(caseRecord), true
}

// snapshot DTOs keep the persisted payload explicit and versioned.
type snapshotFile struct {
	Format  string           `json:"format"`
	Version int              `json:"version"`
	Now     time.Time        `json:"now,omitempty"`
	Cfg     IntakeConfig     `json:"cfg"`
	Balance Balance          `json:"balance"`
	Cases   []snapshotCase   `json:"cases"`
	Parcels []snapshotParcel `json:"parcels"`
}

type snapshotCase struct {
	CaseID    string         `json:"case_id"`
	OrderID   string         `json:"order_id"`
	State     string         `json:"state"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Lines     []snapshotLine `json:"lines"`
}

type snapshotLine struct {
	LineID         string   `json:"line_id"`
	SKU            string   `json:"sku"`
	AuthorizedQty  int      `json:"authorized_qty"`
	ReceivedQty    int      `json:"received_qty"`
	ExceptionQty   int      `json:"exception_qty"`
	InspectResult  string   `json:"inspect_result"`
	Disposition    string   `json:"disposition"`
	Disposed       bool     `json:"disposed"`
	ReceivedFlag   bool     `json:"received_flag"`
	AuthAvailable  int      `json:"auth_available"`
	AuthQuarantine int      `json:"auth_quarantine"`
	Batches        []string `json:"batches,omitempty"`
}

type snapshotParcelLine struct {
	CaseID   string `json:"case_id"`
	LineID   string `json:"line_id"`
	SKU      string `json:"sku"`
	Quantity int    `json:"quantity"`
	Batch    string `json:"batch"`
}

type snapshotParcel struct {
	ParcelID    string               `json:"parcel_id"`
	Fingerprint string               `json:"fingerprint"`
	ReceivedAt  time.Time            `json:"received_at"`
	Lines       []snapshotParcelLine `json:"lines"`
	Results     []ParcelLineResult   `json:"results"`
}

func badSnapshot(message string) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, message)
}

// decodeSnapshot parses and fully validates a payload. Any problem is reported
// as ErrBadSnapshot so Restore can reject the payload without touching the
// live desk.
func decodeSnapshot(data []byte) (*snapshotFile, error) {
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if file.Format != snapshotFormat || file.Version != snapshotVersion {
		return nil, badSnapshot("unsupported snapshot header")
	}

	balance := file.Balance
	if balance.AvailableQty < 0 || balance.QuarantineQty < 0 || balance.ScrappedQty < 0 ||
		balance.ReceivedQty < 0 || balance.OverReceivedQty < 0 || balance.UnauthorizedQty < 0 {
		return nil, badSnapshot("negative balance quantity")
	}

	caseIDs := make(map[string]struct{}, len(file.Cases))
	for caseIndex := range file.Cases {
		snapshotCase := &file.Cases[caseIndex]
		caseID := trimID(snapshotCase.CaseID)
		if caseID == "" {
			return nil, badSnapshot("empty case id")
		}
		if _, duplicate := caseIDs[caseID]; duplicate {
			return nil, badSnapshot("duplicate case id")
		}
		caseIDs[caseID] = struct{}{}
		snapshotCase.CaseID = caseID
		if !validCaseState(snapshotCase.State) {
			return nil, badSnapshot("invalid case state")
		}

		lineIDs := make(map[string]struct{}, len(snapshotCase.Lines))
		for lineIndex := range snapshotCase.Lines {
			line := &snapshotCase.Lines[lineIndex]
			lineID := trimID(line.LineID)
			if lineID == "" {
				return nil, badSnapshot("empty line id")
			}
			if _, duplicate := lineIDs[lineID]; duplicate {
				return nil, badSnapshot("duplicate line id")
			}
			lineIDs[lineID] = struct{}{}
			line.LineID = lineID

			if line.AuthorizedQty <= 0 || line.ReceivedQty < 0 || line.ReceivedQty > line.AuthorizedQty ||
				line.ExceptionQty < 0 || line.AuthAvailable < 0 || line.AuthQuarantine < 0 {
				return nil, badSnapshot("invalid line quantities")
			}
			if line.InspectResult != "" && !validInspectionResult(line.InspectResult) {
				return nil, badSnapshot("invalid inspection result")
			}
			if line.Disposition != "" && !validDisposition(line.Disposition) {
				return nil, badSnapshot("invalid disposition")
			}
			if line.Disposed && line.Disposition == "" {
				return nil, badSnapshot("disposed line without disposition")
			}
			if line.InspectResult == "" && line.Disposition != "" {
				return nil, badSnapshot("disposition without inspection")
			}
			if line.Disposition == DispositionRestock && line.InspectResult != InspectionPass {
				return nil, badSnapshot("restock requires a passing inspection")
			}
		}
	}

	parcelIDs := make(map[string]struct{}, len(file.Parcels))
	for parcelIndex := range file.Parcels {
		parcel := &file.Parcels[parcelIndex]
		parcelID := trimID(parcel.ParcelID)
		if parcelID == "" {
			return nil, badSnapshot("empty parcel id")
		}
		if _, duplicate := parcelIDs[parcelID]; duplicate {
			return nil, badSnapshot("duplicate parcel id")
		}
		parcelIDs[parcelID] = struct{}{}
		parcel.ParcelID = parcelID
		if len(parcel.Lines) == 0 || len(parcel.Results) != len(parcel.Lines) {
			return nil, badSnapshot("parcel lines/results mismatch")
		}

		inputs := make([]ParcelLine, len(parcel.Lines))
		for lineIndex, stored := range parcel.Lines {
			caseID := trimID(stored.CaseID)
			lineID := trimID(stored.LineID)
			if caseID == "" || lineID == "" || stored.Quantity <= 0 {
				return nil, badSnapshot("invalid parcel line")
			}
			normalized := snapshotParcelLine{
				CaseID: caseID, LineID: lineID, SKU: stored.SKU,
				Quantity: stored.Quantity, Batch: stored.Batch,
			}
			parcel.Lines[lineIndex] = normalized
			inputs[lineIndex] = ParcelLine{
				CaseID: normalized.CaseID, LineID: normalized.LineID, SKU: normalized.SKU,
				Quantity: normalized.Quantity, Batch: normalized.Batch,
			}
			result := parcel.Results[lineIndex]
			if result.Quantity != inputs[lineIndex].Quantity || result.Accepted < 0 || result.Excess < 0 ||
				result.Accepted+result.Excess != result.Quantity {
				return nil, badSnapshot("invalid parcel line result")
			}
		}
		if parcelFingerprint(inputs) != parcel.Fingerprint {
			return nil, badSnapshot("parcel fingerprint mismatch")
		}
	}

	return &file, nil
}

// Snapshot serialises the intake desk content for recovery.
func (f *FulfillReturnIntake) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	file := snapshotFile{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Now:     f.now,
		Cfg:     f.cfg,
		Balance: f.balance,
		Cases:   make([]snapshotCase, 0, len(f.caseOrd)),
		Parcels: make([]snapshotParcel, 0, len(f.parcels)),
	}

	for _, caseID := range f.caseOrd {
		record := f.cases[caseID]
		exported := snapshotCase{
			CaseID:    record.id,
			OrderID:   record.orderID,
			State:     record.state,
			CreatedAt: record.createdAt,
			UpdatedAt: record.updatedAt,
			Lines:     make([]snapshotLine, 0, len(record.lines)),
		}
		for _, lineRecord := range record.lines {
			exported.Lines = append(exported.Lines, snapshotLine{
				LineID:         lineRecord.line.LineID,
				SKU:            lineRecord.line.SKU,
				AuthorizedQty:  lineRecord.line.AuthorizedQty,
				ReceivedQty:    lineRecord.line.ReceivedQty,
				ExceptionQty:   lineRecord.line.ExceptionQty,
				InspectResult:  lineRecord.line.InspectResult,
				Disposition:    lineRecord.line.Disposition,
				Disposed:       lineRecord.line.Disposed,
				ReceivedFlag:   lineRecord.received,
				AuthAvailable:  lineRecord.authAvailable,
				AuthQuarantine: lineRecord.authQuarantine,
				Batches:        append([]string(nil), lineRecord.batches...),
			})
		}
		file.Cases = append(file.Cases, exported)
	}

	parcelIDs := make([]string, 0, len(f.parcels))
	for parcelID := range f.parcels {
		parcelIDs = append(parcelIDs, parcelID)
	}
	sort.Strings(parcelIDs)
	for _, parcelID := range parcelIDs {
		record := f.parcels[parcelID]
		exported := snapshotParcel{
			ParcelID:    record.parcelID,
			Fingerprint: record.fingerprint,
			ReceivedAt:  record.receivedAt,
			Lines:       make([]snapshotParcelLine, 0, len(record.entries)),
			Results:     make([]ParcelLineResult, 0, len(record.entries)),
		}
		for _, entry := range record.entries {
			exported.Lines = append(exported.Lines, snapshotParcelLine{
				CaseID:   entry.line.CaseID,
				LineID:   entry.line.LineID,
				SKU:      entry.line.SKU,
				Quantity: entry.line.Quantity,
				Batch:    entry.line.Batch,
			})
			exported.Results = append(exported.Results, entry.result)
		}
		file.Parcels = append(file.Parcels, exported)
	}

	return json.Marshal(file)
}

// Restore replaces the intake desk content with a validated snapshot payload.
// The payload is fully decoded and validated before the live state is swapped,
// so a corrupt payload leaves the current desk untouched.
func (f *FulfillReturnIntake) Restore(data []byte) error {
	file, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	cases := make(map[string]*caseState, len(file.Cases))
	caseOrd := make([]string, 0, len(file.Cases))
	for _, snapshotCase := range file.Cases {
		record := &caseState{
			id:        snapshotCase.CaseID,
			orderID:   snapshotCase.OrderID,
			state:     snapshotCase.State,
			createdAt: snapshotCase.CreatedAt,
			updatedAt: snapshotCase.UpdatedAt,
			lineIndex: make(map[string]*lineState, len(snapshotCase.Lines)),
		}
		for _, storedLine := range snapshotCase.Lines {
			lineRecord := &lineState{
				line: AuthorizedLine{
					LineID:        storedLine.LineID,
					SKU:           storedLine.SKU,
					AuthorizedQty: storedLine.AuthorizedQty,
					ReceivedQty:   storedLine.ReceivedQty,
					ExceptionQty:  storedLine.ExceptionQty,
					InspectResult: storedLine.InspectResult,
					Disposition:   storedLine.Disposition,
					Disposed:      storedLine.Disposed,
				},
				received:       storedLine.ReceivedFlag,
				authAvailable:  storedLine.AuthAvailable,
				authQuarantine: storedLine.AuthQuarantine,
				batches:        append([]string(nil), storedLine.Batches...),
			}
			record.lines = append(record.lines, lineRecord)
			record.lineIndex[lineRecord.line.LineID] = lineRecord
		}
		cases[record.id] = record
		caseOrd = append(caseOrd, record.id)
	}

	parcels := make(map[string]*parcelRecord, len(file.Parcels))
	for _, storedParcel := range file.Parcels {
		record := &parcelRecord{
			parcelID:    storedParcel.ParcelID,
			fingerprint: storedParcel.Fingerprint,
			receivedAt:  storedParcel.ReceivedAt,
		}
		results := make([]ParcelLineResult, 0, len(storedParcel.Lines))
		for index, storedLine := range storedParcel.Lines {
			input := ParcelLine{
				CaseID:   storedLine.CaseID,
				LineID:   storedLine.LineID,
				SKU:      storedLine.SKU,
				Quantity: storedLine.Quantity,
				Batch:    storedLine.Batch,
			}
			result := storedParcel.Results[index]
			record.entries = append(record.entries, parcelEntry{line: input, result: result})
			results = append(results, result)
		}
		record.receipt = ParcelReceipt{
			ParcelID:   record.parcelID,
			Lines:      results,
			ReceivedAt: record.receivedAt,
		}
		parcels[record.parcelID] = record
	}

	f.mu.Lock()
	f.cfg = file.Cfg
	f.now = file.Now
	f.balance = file.Balance
	f.cases = cases
	f.caseOrd = caseOrd
	f.parcels = parcels
	f.mu.Unlock()
	return nil
}
