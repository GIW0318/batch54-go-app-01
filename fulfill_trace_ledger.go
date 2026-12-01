package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidShipmentID  = errors.New("invalid shipment id")
	ErrInvalidWaybill     = errors.New("invalid waybill")
	ErrShipmentExists     = errors.New("shipment already registered")
	ErrShipmentNotFound   = errors.New("shipment not found")
	ErrInvalidCarrier     = errors.New("invalid carrier")
	ErrInvalidNode        = errors.New("invalid standard node")
	ErrInvalidNodeSeq     = errors.New("invalid node sequence")
	ErrInvalidScanTime    = errors.New("invalid scan time")
	ErrInvalidExceptionID = errors.New("invalid exception id")
	ErrExceptionExists    = errors.New("exception already exists")
	ErrExceptionNotFound  = errors.New("exception not found")
	ErrExceptionState     = errors.New("exception not allowed in this state")
	ErrExceptionClosed    = errors.New("exception already resolved")
	ErrTerminalState      = errors.New("shipment is already delivered")
	ErrMappingLimit       = errors.New("node mapping limit reached")
	ErrQuarantineLimit    = errors.New("quarantine limit reached")
	ErrBadSnapshot        = errors.New("malformed trace ledger")
)

// Standard node ladder shared by every carrier.
const (
	NodeCreated        = "created"
	NodePickedUp       = "picked_up"
	NodeInTransit      = "in_transit"
	NodeOutForDelivery = "out_for_delivery"
	NodeDelivered      = "delivered"
)

// Exception lifecycle states.
const (
	ExceptionStateOpen     = "open"
	ExceptionStateResolved = "resolved"
)

// History entry kinds.
const (
	HistoryKindScan      = "scan"
	HistoryKindException = "exception"
)

// LedgerConfig carries the retention caps of the ledger.
type LedgerConfig struct {
	MaxHistoryPerShipment    int
	MaxMappingsPerCarrier    int
	MaxQuarantinePerShipment int
}

// Shipment is one outbound parcel tracked by the ledger.
type Shipment struct {
	ID           string
	Waybill      string
	State        string
	HistoryCount int
	PendingCount int
}

// ScanEvent is one carrier scan handed to the ledger.
type ScanEvent struct {
	Carrier    string
	Code       string
	Waybill    string
	NodeSeq    int
	OccurredAt time.Time
}

// ScanResult reports how one scan event was folded into a shipment.
type ScanResult struct {
	State          string
	Advanced       bool
	Ignored        bool
	Duplicate      bool
	PendingMapping bool
}

// NodeMapping translates one carrier node code to a standard node.
type NodeMapping struct {
	Carrier string
	Code    string
	Node    string
}

// Exception is one bypass record attached to a shipment.
type Exception struct {
	ID         string
	ShipmentID string
	Reason     string
	Note       string
	State      string
	OpenedAt   time.Time
	ClosedAt   time.Time
}

// HistoryEntry is one record in the shipment scan history.
type HistoryEntry struct {
	Kind       string
	Node       string
	NodeSeq    int
	OccurredAt time.Time
	Ref        string
	Ignored    bool
}

// FulfillTraceLedger owns the node dictionary and the per-shipment ledger.
type FulfillTraceLedger struct {
	cfg LedgerConfig
	now time.Time
}

// NewFulfillTraceLedger builds an empty ledger with the given caps.
func NewFulfillTraceLedger(cfg LedgerConfig) *FulfillTraceLedger {
	if cfg.MaxHistoryPerShipment == 0 {
		cfg.MaxHistoryPerShipment = 16
	}
	if cfg.MaxMappingsPerCarrier == 0 {
		cfg.MaxMappingsPerCarrier = 512
	}
	if cfg.MaxQuarantinePerShipment == 0 {
		cfg.MaxQuarantinePerShipment = 32
	}
	return &FulfillTraceLedger{cfg: cfg}
}

// Config returns the effective retention caps.
func (f *FulfillTraceLedger) Config() LedgerConfig {
	return f.cfg
}

// SetNow moves the clock used for scans and exceptions.
func (f *FulfillTraceLedger) SetNow(now time.Time) {
	f.now = now
}

// RegisterShipment creates one shipment in the created state.
func (f *FulfillTraceLedger) RegisterShipment(shipmentID, waybill string) (Shipment, error) {
	return Shipment{}, errNotImplemented
}

// TransferWaybill switches the waybill of a shipment.
func (f *FulfillTraceLedger) TransferWaybill(shipmentID, newWaybill string) (Shipment, error) {
	return Shipment{}, errNotImplemented
}

// ApplyScan folds one carrier scan into a shipment ledger.
func (f *FulfillTraceLedger) ApplyScan(shipmentID string, scan ScanEvent) (ScanResult, error) {
	return ScanResult{}, errNotImplemented
}

// MapNodeCode registers one carrier node code in the dictionary.
func (f *FulfillTraceLedger) MapNodeCode(carrier, code, node string) (NodeMapping, error) {
	return NodeMapping{}, errNotImplemented
}

// GetState returns the current standard node of a shipment.
func (f *FulfillTraceLedger) GetState(shipmentID string) (string, error) {
	return "", errNotImplemented
}

// AddException opens a bypass exception on a shipment.
func (f *FulfillTraceLedger) AddException(shipmentID, exceptionID, reason string) (Exception, error) {
	return Exception{}, errNotImplemented
}

// ResolveException closes one open exception.
func (f *FulfillTraceLedger) ResolveException(shipmentID, exceptionID, note string) (Exception, error) {
	return Exception{}, errNotImplemented
}

// ListHistory returns the shipment history ordered by node sequence and time.
func (f *FulfillTraceLedger) ListHistory(shipmentID string) ([]HistoryEntry, error) {
	return nil, errNotImplemented
}

// PendingScans returns the quarantined scans of a shipment.
func (f *FulfillTraceLedger) PendingScans(shipmentID string) []ScanEvent {
	return nil
}

// ReapplyQuarantined retries quarantined scans after the dictionary changed.
func (f *FulfillTraceLedger) ReapplyQuarantined(shipmentID string) (int, error) {
	return 0, errNotImplemented
}

// ExportLedger serialises shipments, history, exceptions and quarantine.
func (f *FulfillTraceLedger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreLedger replaces the ledger content with a snapshot payload.
func (f *FulfillTraceLedger) RestoreLedger(data []byte) error {
	return errNotImplemented
}
