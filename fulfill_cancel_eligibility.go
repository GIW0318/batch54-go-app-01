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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidOrderID        = errors.New("invalid order id")
	ErrOrderExists           = errors.New("order already registered")
	ErrOrderNotFound         = errors.New("order not found")
	ErrInvalidLineID         = errors.New("invalid order line id")
	ErrLineExists            = errors.New("order line already registered")
	ErrLineNotFound          = errors.New("order line not found")
	ErrInvalidCarrierID      = errors.New("invalid carrier id")
	ErrInvalidHandoverStatus = errors.New("invalid handover status")
	ErrInvalidWatermark      = errors.New("invalid handover watermark")
	ErrWatermarkBackwards    = errors.New("handover watermark did not advance")
	ErrLineLimit             = errors.New("order line limit reached")
	ErrNoLines               = errors.New("order has no lines")
	ErrNoVerdict             = errors.New("order has no cancel verdict")
	ErrBadSnapshot           = errors.New("malformed eligibility snapshot")
)

// Handover statuses reported by the warehouse and carrier feeds.
const (
	LineNotHanded       = "not_handed"
	LineHandedNotPicked = "handed_not_picked"
	LinePicked          = "picked"
	LineDelivered       = "delivered"
)

// Cancel eligibility results.
const (
	VerdictCancellable = "cancellable"
	VerdictIntercept   = "intercept"
	VerdictReturn      = "return"
)

// Verdict states.
const (
	VerdictStateActive  = "active"
	VerdictStateInvalid = "invalidated"
	VerdictStateExpired = "expired"
)

// Snapshot header markers and audit retirement reasons.
const (
	snapshotFormat  = "gsb/batch54-go-app-fulfill-04/fulfill_cancel_eligibility"
	snapshotVersion = 1

	retireReasonWatermark = "watermark_advanced"
	retireReasonExplicit  = "explicit_expire"
)

// EligibilityConfig bounds one eligibility ledger.
type EligibilityConfig struct {
	InterceptWindow   time.Duration
	MaxLinesPerOrder  int
	MaxVerdictHistory int
}

// OrderRecord is the fulfillment-facing view of one paid order.
type OrderRecord struct {
	OrderID    string
	Watermark  int
	LineCount  int
	PaidAt     time.Time
	HasVerdict bool
}

// OrderLine is one fulfillment unit of an order.
type OrderLine struct {
	OrderID    string
	LineID     string
	CarrierID  string
	Status     string
	HandoverAt time.Time
	Watermark  int
}

// Watermark is the handover watermark of one order.
type Watermark struct {
	OrderID     string
	Seq         int
	Previous    int
	AdvancedAt  time.Time
	Invalidated bool
}

// LineVerdict is the eligibility of a single order line.
type LineVerdict struct {
	OrderID        string
	LineID         string
	CarrierID      string
	Result         string
	Watermark      int
	VerdictVersion int
	Valid          bool
}

// OrderVerdict is the single current cancel verdict of an order.
type OrderVerdict struct {
	OrderID          string
	Watermark        int
	VerdictVersion   int
	State            string
	Cancellable      int
	Intercept        int
	Return           int
	WholeCancellable bool
	Lines            []LineVerdict
	CreatedAt        time.Time
	InvalidatedAt    time.Time
}

// verdictRecord keeps one verdict version together with its audit reason.
type verdictRecord struct {
	OrderVerdict
	RetireReason string
}

// orderState is the mutable ledger state of one order.
type orderState struct {
	OrderID    string
	Watermark  int
	PaidAt     time.Time
	Lines      []*OrderLine
	lineByID   map[string]*OrderLine
	Verdicts   []*verdictRecord
	VersionSeq int
}

// FulfillCancelEligibility answers whether paid order lines may be cancelled.
//
// Watermark advance, verdict generation and verdict invalidation all run under
// one mutex critical section. A concurrent boundary read therefore observes
// either the complete old-watermark verdict or the complete new-watermark
// verdict, never a mixed version.
type FulfillCancelEligibility struct {
	cfg    EligibilityConfig
	mu     sync.Mutex
	now    time.Time
	orders map[string]*orderState
}

// NewFulfillCancelEligibility builds an empty eligibility ledger.
func NewFulfillCancelEligibility(cfg EligibilityConfig) *FulfillCancelEligibility {
	return &FulfillCancelEligibility{
		cfg:    cfg,
		orders: make(map[string]*orderState),
	}
}

// Config returns the windows and caps the ledger was built with.
func (f *FulfillCancelEligibility) Config() EligibilityConfig {
	return f.cfg
}

// SetNow moves the clock used for the intercept window.
func (f *FulfillCancelEligibility) SetNow(now time.Time) {
	f.mu.Lock()
	f.now = now
	f.mu.Unlock()
}

func (f *FulfillCancelEligibility) clockLocked() time.Time {
	if !f.now.IsZero() {
		return f.now
	}
	return time.Now()
}

func (f *FulfillCancelEligibility) ensureLocked() {
	if f.orders == nil {
		f.orders = make(map[string]*orderState)
	}
}

func (f *FulfillCancelEligibility) maxLinesLocked() int {
	if f.cfg.MaxLinesPerOrder > 0 {
		return f.cfg.MaxLinesPerOrder
	}
	return 1 << 30
}

func (f *FulfillCancelEligibility) maxHistoryLocked() int {
	if f.cfg.MaxVerdictHistory > 0 {
		return f.cfg.MaxVerdictHistory
	}
	return 1 << 30
}

func validHandoverStatus(status string) bool {
	switch status {
	case LineNotHanded, LineHandedNotPicked, LinePicked, LineDelivered:
		return true
	default:
		return false
	}
}

func orderRecordOf(order *orderState) OrderRecord {
	return OrderRecord{
		OrderID:    order.OrderID,
		Watermark:  order.Watermark,
		LineCount:  len(order.Lines),
		PaidAt:     order.PaidAt,
		HasVerdict: len(order.Verdicts) > 0,
	}
}

func cloneVerdict(verdict *OrderVerdict) OrderVerdict {
	clone := *verdict
	clone.Lines = append([]LineVerdict(nil), verdict.Lines...)
	return clone
}

// decideLineLocked computes the row-level conclusion at the order's current
// watermark. The caller must hold f.mu.
func (f *FulfillCancelEligibility) decideLineLocked(order *orderState, line *OrderLine, now time.Time) string {
	switch line.Status {
	case LinePicked, LineDelivered:
		return VerdictReturn
	case LineHandedNotPicked:
		return VerdictIntercept
	case LineNotHanded:
		// The intercept window starts at payment time: an unhanded line inside
		// the window is cancellable; once the window has passed it needs intercept.
		if now.Sub(order.PaidAt) > f.cfg.InterceptWindow {
			return VerdictIntercept
		}
		return VerdictCancellable
	default:
		// UpdateHandover and Restore reject unknown statuses; this is a defensive
		// conservative bound for any unexpected state.
		return VerdictIntercept
	}
}

// RegisterOrder opens a paid order with watermark zero and records payment time.
func (f *FulfillCancelEligibility) RegisterOrder(orderID string) (OrderRecord, error) {
	if strings.TrimSpace(orderID) == "" {
		return OrderRecord{}, ErrInvalidOrderID
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureLocked()
	if _, exists := f.orders[orderID]; exists {
		return OrderRecord{}, ErrOrderExists
	}

	order := &orderState{
		OrderID:   orderID,
		Watermark: 0,
		PaidAt:    f.clockLocked(),
		lineByID:  make(map[string]*OrderLine),
	}
	f.orders[orderID] = order
	return orderRecordOf(order), nil
}

// RegisterLine adds one fulfillment line to an order.
func (f *FulfillCancelEligibility) RegisterLine(orderID, lineID, carrierID string) (OrderLine, error) {
	if strings.TrimSpace(lineID) == "" {
		return OrderLine{}, ErrInvalidLineID
	}
	if strings.TrimSpace(carrierID) == "" {
		return OrderLine{}, ErrInvalidCarrierID
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return OrderLine{}, ErrOrderNotFound
	}
	if _, exists := order.lineByID[lineID]; exists {
		return OrderLine{}, ErrLineExists
	}
	if len(order.Lines) >= f.maxLinesLocked() {
		return OrderLine{}, ErrLineLimit
	}

	line := &OrderLine{
		OrderID:    orderID,
		LineID:     lineID,
		CarrierID:  carrierID,
		Status:     LineNotHanded,
		HandoverAt: time.Time{},
		Watermark:  order.Watermark,
	}
	order.Lines = append(order.Lines, line)
	order.lineByID[lineID] = line
	return *line, nil
}

// GetOrder returns one order by id.
func (f *FulfillCancelEligibility) GetOrder(orderID string) (OrderRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return OrderRecord{}, false
	}
	return orderRecordOf(order), true
}

// UpdateHandover records the handover status carried by the fulfillment feed.
func (f *FulfillCancelEligibility) UpdateHandover(orderID, lineID, status string, at time.Time) (OrderLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return OrderLine{}, ErrOrderNotFound
	}
	line, ok := order.lineByID[lineID]
	if !ok {
		return OrderLine{}, ErrLineNotFound
	}
	if !validHandoverStatus(status) {
		return OrderLine{}, ErrInvalidHandoverStatus
	}

	line.Status = status
	line.HandoverAt = at
	// Lines of every carrier stamp the unified order watermark.
	line.Watermark = order.Watermark
	return *line, nil
}

// AdvanceWatermark moves the order handover watermark and retires the active
// verdict. The move and the invalidation commit in the same critical section.
func (f *FulfillCancelEligibility) AdvanceWatermark(orderID string, seq int) (Watermark, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return Watermark{}, ErrOrderNotFound
	}
	if seq <= order.Watermark {
		return Watermark{}, ErrWatermarkBackwards
	}

	previous := order.Watermark
	order.Watermark = seq
	advancedAt := f.clockLocked()

	invalidated := false
	if count := len(order.Verdicts); count > 0 {
		current := order.Verdicts[count-1]
		if current.State == VerdictStateActive {
			current.State = VerdictStateInvalid
			current.InvalidatedAt = advancedAt
			current.RetireReason = retireReasonWatermark
			invalidated = true
		}
	}

	return Watermark{
		OrderID:     orderID,
		Seq:         seq,
		Previous:    previous,
		AdvancedAt:  advancedAt,
		Invalidated: invalidated,
	}, nil
}

// EvaluateLine computes the eligibility of one line at the current watermark.
// It is a read-only computation: it stores no verdict and never mutates the
// line state or the order watermark.
func (f *FulfillCancelEligibility) EvaluateLine(orderID, lineID string) (LineVerdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return LineVerdict{}, ErrOrderNotFound
	}
	line, ok := order.lineByID[lineID]
	if !ok {
		return LineVerdict{}, ErrLineNotFound
	}

	return LineVerdict{
		OrderID:        order.OrderID,
		LineID:         line.LineID,
		CarrierID:      line.CarrierID,
		Result:         f.decideLineLocked(order, line, f.clockLocked()),
		Watermark:      order.Watermark,
		VerdictVersion: order.VersionSeq,
		Valid:          true,
	}, nil
}

// EvaluateOrder computes or returns the single verdict of the current watermark.
// Repeated evaluation at the same watermark returns the stored version; a new
// version is produced only after the watermark advances or the current verdict
// is explicitly expired.
func (f *FulfillCancelEligibility) EvaluateOrder(orderID string) (OrderVerdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return OrderVerdict{}, ErrOrderNotFound
	}
	if len(order.Lines) == 0 {
		return OrderVerdict{}, ErrNoLines
	}

	if count := len(order.Verdicts); count > 0 {
		current := order.Verdicts[count-1]
		if current.State == VerdictStateActive && current.Watermark == order.Watermark {
			return cloneVerdict(&current.OrderVerdict), nil
		}
	}

	now := f.clockLocked()
	version := order.VersionSeq + 1
	order.VersionSeq = version

	lineVerdicts := make([]LineVerdict, 0, len(order.Lines))
	var cancellable, intercept, returned int
	for _, line := range order.Lines {
		result := f.decideLineLocked(order, line, now)
		lineVerdicts = append(lineVerdicts, LineVerdict{
			OrderID:        order.OrderID,
			LineID:         line.LineID,
			CarrierID:      line.CarrierID,
			Result:         result,
			Watermark:      order.Watermark,
			VerdictVersion: version,
			Valid:          true,
		})
		switch result {
		case VerdictCancellable:
			cancellable++
		case VerdictIntercept:
			intercept++
		case VerdictReturn:
			returned++
		}
	}

	record := &verdictRecord{
		OrderVerdict: OrderVerdict{
			OrderID:          order.OrderID,
			Watermark:        order.Watermark,
			VerdictVersion:   version,
			State:            VerdictStateActive,
			Cancellable:      cancellable,
			Intercept:        intercept,
			Return:           returned,
			WholeCancellable: cancellable == len(order.Lines),
			Lines:            lineVerdicts,
			CreatedAt:        now,
		},
	}
	order.Verdicts = append(order.Verdicts, record)

	// Hard history cap: evict the oldest version first.
	if maxHistory := f.maxHistoryLocked(); len(order.Verdicts) > maxHistory {
		order.Verdicts = order.Verdicts[len(order.Verdicts)-maxHistory:]
	}

	return cloneVerdict(&record.OrderVerdict), nil
}

// GetVerdict returns the latest verdict record, including invalidated or
// expired audit versions.
func (f *FulfillCancelEligibility) GetVerdict(orderID string) (OrderVerdict, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok || len(order.Verdicts) == 0 {
		return OrderVerdict{}, false
	}
	current := order.Verdicts[len(order.Verdicts)-1]
	return cloneVerdict(&current.OrderVerdict), true
}

// ExpireVerdict retires the active verdict without touching fulfillment state.
func (f *FulfillCancelEligibility) ExpireVerdict(orderID string) (OrderVerdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return OrderVerdict{}, ErrOrderNotFound
	}
	if len(order.Verdicts) == 0 {
		return OrderVerdict{}, ErrNoVerdict
	}
	current := order.Verdicts[len(order.Verdicts)-1]
	if current.State != VerdictStateActive {
		return OrderVerdict{}, ErrNoVerdict
	}

	now := f.clockLocked()
	current.State = VerdictStateExpired
	current.InvalidatedAt = now
	current.RetireReason = retireReasonExplicit
	return cloneVerdict(&current.OrderVerdict), nil
}

// ListLines lists the order lines in registration order.
func (f *FulfillCancelEligibility) ListLines(orderID string) []OrderLine {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return nil
	}
	lines := make([]OrderLine, 0, len(order.Lines))
	for _, line := range order.Lines {
		lines = append(lines, *line)
	}
	return lines
}

// VerdictHistory lists verdict versions from oldest to newest.
func (f *FulfillCancelEligibility) VerdictHistory(orderID string) []OrderVerdict {
	f.mu.Lock()
	defer f.mu.Unlock()

	order, ok := f.orders[orderID]
	if !ok {
		return nil
	}
	history := make([]OrderVerdict, 0, len(order.Verdicts))
	for _, record := range order.Verdicts {
		history = append(history, cloneVerdict(&record.OrderVerdict))
	}
	return history
}

// snapshotFile is the exported envelope of one eligibility ledger.
type snapshotFile struct {
	Format          string          `json:"format"`
	SnapshotVersion int             `json:"snapshot_version"`
	Orders          []snapshotOrder `json:"orders"`
}

type snapshotOrder struct {
	OrderID    string            `json:"order_id"`
	Watermark  int               `json:"watermark"`
	PaidAt     time.Time         `json:"paid_at"`
	VersionSeq int               `json:"version_seq"`
	Lines      []snapshotLine    `json:"lines"`
	Verdicts   []snapshotVerdict `json:"verdicts"`
}

type snapshotLine struct {
	LineID     string    `json:"line_id"`
	CarrierID  string    `json:"carrier_id"`
	Status     string    `json:"status"`
	HandoverAt time.Time `json:"handover_at"`
	Watermark  int       `json:"watermark"`
}

type snapshotVerdict struct {
	OrderID          string        `json:"order_id"`
	Watermark        int           `json:"watermark"`
	VerdictVersion   int           `json:"verdict_version"`
	State            string        `json:"state"`
	RetireReason     string        `json:"retire_reason"`
	Cancellable      int           `json:"cancellable"`
	Intercept        int           `json:"intercept"`
	Return           int           `json:"return"`
	WholeCancellable bool          `json:"whole_cancellable"`
	CreatedAt        time.Time     `json:"created_at"`
	InvalidatedAt    time.Time     `json:"invalidated_at"`
	Lines            []LineVerdict `json:"lines"`
}

// Snapshot serializes orders, lines, watermarks and verdict history. The whole
// ledger is copied into a plain DTO under the lock, so the bytes never show a
// half-updated order.
func (f *FulfillCancelEligibility) Snapshot() ([]byte, error) {
	f.mu.Lock()
	file := snapshotFile{
		Format:          snapshotFormat,
		SnapshotVersion: snapshotVersion,
		Orders:          make([]snapshotOrder, 0, len(f.orders)),
	}

	orderIDs := make([]string, 0, len(f.orders))
	for orderID := range f.orders {
		orderIDs = append(orderIDs, orderID)
	}
	sort.Strings(orderIDs)

	for _, orderID := range orderIDs {
		order := f.orders[orderID]
		exported := snapshotOrder{
			OrderID:    order.OrderID,
			Watermark:  order.Watermark,
			PaidAt:     order.PaidAt,
			VersionSeq: order.VersionSeq,
			Lines:      make([]snapshotLine, 0, len(order.Lines)),
			Verdicts:   make([]snapshotVerdict, 0, len(order.Verdicts)),
		}
		for _, line := range order.Lines {
			exported.Lines = append(exported.Lines, snapshotLine{
				LineID:     line.LineID,
				CarrierID:  line.CarrierID,
				Status:     line.Status,
				HandoverAt: line.HandoverAt,
				Watermark:  line.Watermark,
			})
		}
		for _, record := range order.Verdicts {
			exported.Verdicts = append(exported.Verdicts, snapshotVerdict{
				OrderID:          record.OrderID,
				Watermark:        record.Watermark,
				VerdictVersion:   record.VerdictVersion,
				State:            record.State,
				RetireReason:     record.RetireReason,
				Cancellable:      record.Cancellable,
				Intercept:        record.Intercept,
				Return:           record.Return,
				WholeCancellable: record.WholeCancellable,
				CreatedAt:        record.CreatedAt,
				InvalidatedAt:    record.InvalidatedAt,
				Lines:            append([]LineVerdict(nil), record.Lines...),
			})
		}
		file.Orders = append(file.Orders, exported)
	}
	f.mu.Unlock()

	return json.Marshal(file)
}

// decodeSnapshot parses and fully validates a snapshot payload. Any structural
// problem is reported as ErrBadSnapshot so Restore can reject the payload
// without touching the live ledger.
func decodeSnapshot(data []byte) (*snapshotFile, error) {
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if file.Format != snapshotFormat || file.SnapshotVersion != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported snapshot header", ErrBadSnapshot)
	}

	seenOrders := make(map[string]struct{}, len(file.Orders))
	for orderIndex := range file.Orders {
		order := &file.Orders[orderIndex]
		if strings.TrimSpace(order.OrderID) == "" {
			return nil, fmt.Errorf("%w: empty order id", ErrBadSnapshot)
		}
		if _, duplicated := seenOrders[order.OrderID]; duplicated {
			return nil, fmt.Errorf("%w: duplicate order id %q", ErrBadSnapshot, order.OrderID)
		}
		seenOrders[order.OrderID] = struct{}{}
		if order.Watermark < 0 || order.VersionSeq < 0 {
			return nil, fmt.Errorf("%w: negative watermark or version sequence", ErrBadSnapshot)
		}

		lineIDs := make(map[string]struct{}, len(order.Lines))
		for lineIndex := range order.Lines {
			line := &order.Lines[lineIndex]
			if strings.TrimSpace(line.LineID) == "" || strings.TrimSpace(line.CarrierID) == "" {
				return nil, fmt.Errorf("%w: empty line or carrier id", ErrBadSnapshot)
			}
			if _, duplicated := lineIDs[line.LineID]; duplicated {
				return nil, fmt.Errorf("%w: duplicate line id %q", ErrBadSnapshot, line.LineID)
			}
			lineIDs[line.LineID] = struct{}{}
			if !validHandoverStatus(line.Status) || line.Watermark < 0 {
				return nil, fmt.Errorf("%w: invalid line state", ErrBadSnapshot)
			}
		}

		lastVersion := 0
		for verdictIndex := range order.Verdicts {
			verdict := &order.Verdicts[verdictIndex]
			if verdict.VerdictVersion <= lastVersion {
				return nil, fmt.Errorf("%w: verdict versions are not strictly increasing", ErrBadSnapshot)
			}
			lastVersion = verdict.VerdictVersion
			switch verdict.State {
			case VerdictStateActive, VerdictStateInvalid, VerdictStateExpired:
			default:
				return nil, fmt.Errorf("%w: invalid verdict state", ErrBadSnapshot)
			}
			if verdict.Watermark < 0 || len(verdict.Lines) != len(order.Lines) {
				return nil, fmt.Errorf("%w: verdict line set does not match order lines", ErrBadSnapshot)
			}
			if verdict.Cancellable < 0 || verdict.Intercept < 0 || verdict.Return < 0 ||
				verdict.Cancellable+verdict.Intercept+verdict.Return != len(verdict.Lines) {
				return nil, fmt.Errorf("%w: verdict counts do not sum to line count", ErrBadSnapshot)
			}
			wantWhole := len(verdict.Lines) > 0 && verdict.Cancellable == len(verdict.Lines)
			if verdict.WholeCancellable != wantWhole {
				return nil, fmt.Errorf("%w: whole-order flag inconsistent", ErrBadSnapshot)
			}
			for _, lineVerdict := range verdict.Lines {
				if _, known := lineIDs[lineVerdict.LineID]; !known {
					return nil, fmt.Errorf("%w: verdict references unknown line %q", ErrBadSnapshot, lineVerdict.LineID)
				}
				switch lineVerdict.Result {
				case VerdictCancellable, VerdictIntercept, VerdictReturn:
				default:
					return nil, fmt.Errorf("%w: invalid line verdict result", ErrBadSnapshot)
				}
			}
		}
		if order.VersionSeq < lastVersion {
			return nil, fmt.Errorf("%w: version sequence behind verdict history", ErrBadSnapshot)
		}
	}
	return &file, nil
}

// Restore replaces the ledger with a snapshot. The payload is fully decoded and
// validated into a fresh ledger first; only then is the live map swapped under
// the lock. A corrupt payload returns ErrBadSnapshot and leaves the current
// data untouched (all-or-nothing).
func (f *FulfillCancelEligibility) Restore(data []byte) error {
	file, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	restored := make(map[string]*orderState, len(file.Orders))
	for _, snapshotOrder := range file.Orders {
		order := &orderState{
			OrderID:    snapshotOrder.OrderID,
			Watermark:  snapshotOrder.Watermark,
			PaidAt:     snapshotOrder.PaidAt,
			VersionSeq: snapshotOrder.VersionSeq,
			lineByID:   make(map[string]*OrderLine, len(snapshotOrder.Lines)),
		}
		for _, snapshotLine := range snapshotOrder.Lines {
			line := &OrderLine{
				OrderID:    snapshotOrder.OrderID,
				LineID:     snapshotLine.LineID,
				CarrierID:  snapshotLine.CarrierID,
				Status:     snapshotLine.Status,
				HandoverAt: snapshotLine.HandoverAt,
				Watermark:  snapshotLine.Watermark,
			}
			order.Lines = append(order.Lines, line)
			order.lineByID[line.LineID] = line
		}
		for _, snapshotVerdict := range snapshotOrder.Verdicts {
			record := &verdictRecord{
				RetireReason: snapshotVerdict.RetireReason,
				OrderVerdict: OrderVerdict{
					OrderID:          snapshotVerdict.OrderID,
					Watermark:        snapshotVerdict.Watermark,
					VerdictVersion:   snapshotVerdict.VerdictVersion,
					State:            snapshotVerdict.State,
					Cancellable:      snapshotVerdict.Cancellable,
					Intercept:        snapshotVerdict.Intercept,
					Return:           snapshotVerdict.Return,
					WholeCancellable: snapshotVerdict.WholeCancellable,
					Lines:            append([]LineVerdict(nil), snapshotVerdict.Lines...),
					CreatedAt:        snapshotVerdict.CreatedAt,
					InvalidatedAt:    snapshotVerdict.InvalidatedAt,
				},
			}
			order.Verdicts = append(order.Verdicts, record)
		}
		restored[order.OrderID] = order
	}

	f.mu.Lock()
	f.orders = restored
	f.mu.Unlock()
	return nil
}
