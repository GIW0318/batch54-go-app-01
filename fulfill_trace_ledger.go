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

const (
	NodeCreated        = "created"
	NodePickedUp       = "picked_up"
	NodeInTransit      = "in_transit"
	NodeOutForDelivery = "out_for_delivery"
	NodeDelivered      = "delivered"

	ExceptionStateOpen     = "open"
	ExceptionStateResolved = "resolved"

	HistoryKindScan      = "scan"
	HistoryKindException = "exception"

	snapshotVersion = 1
)

type LedgerConfig struct {
	MaxHistoryPerShipment    int
	MaxMappingsPerCarrier    int
	MaxQuarantinePerShipment int
}

type Shipment struct {
	ID           string
	Waybill      string
	State        string
	HistoryCount int
	PendingCount int
}

type ScanEvent struct {
	Carrier    string
	Code       string
	Waybill    string
	NodeSeq    int
	OccurredAt time.Time
}

type ScanResult struct {
	State          string
	Advanced       bool
	Ignored        bool
	Duplicate      bool
	PendingMapping bool
}

type NodeMapping struct {
	Carrier string
	Code    string
	Node    string
}

type Exception struct {
	ID         string
	ShipmentID string
	Reason     string
	Note       string
	State      string
	OpenedAt   time.Time
	ClosedAt   time.Time
}

type HistoryEntry struct {
	Kind       string
	Node       string
	NodeSeq    int
	OccurredAt time.Time
	Ref        string
	Ignored    bool
}

type scanKey struct {
	Seq int
	At  time.Time
}

type shipmentRecord struct {
	ID         string
	Waybill    string
	State      string
	History    []HistoryEntry
	Exceptions []Exception
	Pending    []ScanEvent
	Seen       map[scanKey]struct{}
	SeqNodes   map[int]string
	LastSeq    int
}

type ledgerSnapshot struct {
	Version   int                          `json:"version"`
	Config    LedgerConfig                 `json:"config"`
	Mappings  map[string]map[string]string `json:"mappings"`
	Waybills  map[string]string            `json:"waybills"`
	Shipments []shipmentSnapshot           `json:"shipments"`
}

type shipmentSnapshot struct {
	ID         string            `json:"id"`
	Waybill    string            `json:"waybill"`
	State      string            `json:"state"`
	History    []HistoryEntry    `json:"history"`
	Exceptions []Exception       `json:"exceptions"`
	Pending    []ScanEvent       `json:"pending"`
	SeenKeys   []scanKeySnapshot `json:"seenKeys"`
	SeqNodes   map[int]string    `json:"seqNodes"`
	LastSeq    int               `json:"lastSeq"`
}

type scanKeySnapshot struct {
	Seq int       `json:"seq"`
	At  time.Time `json:"at"`
}

type FulfillTraceLedger struct {
	mu        sync.Mutex
	cfg       LedgerConfig
	now       time.Time
	mappings  map[string]map[string]string
	shipments map[string]*shipmentRecord
	waybills  map[string]string
}

var standardNodeRank = map[string]int{
	NodeCreated:        0,
	NodePickedUp:       1,
	NodeInTransit:      2,
	NodeOutForDelivery: 3,
	NodeDelivered:      4,
}

func NewFulfillTraceLedger(cfg LedgerConfig) *FulfillTraceLedger {
	return &FulfillTraceLedger{
		cfg:       normalizeLedgerConfig(cfg),
		mappings:  make(map[string]map[string]string),
		shipments: make(map[string]*shipmentRecord),
		waybills:  make(map[string]string),
	}
}

func normalizeLedgerConfig(cfg LedgerConfig) LedgerConfig {
	if cfg.MaxHistoryPerShipment <= 0 {
		cfg.MaxHistoryPerShipment = 16
	}
	if cfg.MaxMappingsPerCarrier <= 0 {
		cfg.MaxMappingsPerCarrier = 512
	}
	if cfg.MaxQuarantinePerShipment <= 0 {
		cfg.MaxQuarantinePerShipment = 32
	}
	return cfg
}

func (f *FulfillTraceLedger) ensureInitializedLocked() {
	f.cfg = normalizeLedgerConfig(f.cfg)
	if f.mappings == nil {
		f.mappings = make(map[string]map[string]string)
	}
	if f.shipments == nil {
		f.shipments = make(map[string]*shipmentRecord)
	}
	if f.waybills == nil {
		f.waybills = make(map[string]string)
	}
}

func (f *FulfillTraceLedger) Config() LedgerConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return normalizeLedgerConfig(f.cfg)
}

func (f *FulfillTraceLedger) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

func (f *FulfillTraceLedger) currentTimeLocked() time.Time {
	if !f.now.IsZero() {
		return f.now
	}
	return time.Now()
}

func shipmentView(record *shipmentRecord) Shipment {
	return Shipment{
		ID:           record.ID,
		Waybill:      record.Waybill,
		State:        record.State,
		HistoryCount: len(record.History),
		PendingCount: len(record.Pending),
	}
}

func scanDedupKey(scan ScanEvent) scanKey {
	return scanKey{Seq: scan.NodeSeq, At: scan.OccurredAt.UTC()}
}

func isValidStandardNode(node string) bool {
	_, ok := standardNodeRank[node]
	return ok
}

func sortHistoryEntries(entries []HistoryEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].NodeSeq != entries[j].NodeSeq {
			return entries[i].NodeSeq < entries[j].NodeSeq
		}
		return entries[i].OccurredAt.Before(entries[j].OccurredAt)
	})
}

func compactHistoryEntries(entries []HistoryEntry, limit int) []HistoryEntry {
	if limit <= 0 {
		limit = 16
	}
	if len(entries) <= limit {
		sortHistoryEntries(entries)
		return entries
	}

	sortHistoryEntries(entries)
	total := len(entries)
	keep := make([]bool, total)
	mandatory := make(map[int]struct{})
	mandatory[0] = struct{}{}
	mandatory[total-1] = struct{}{}
	for index, entry := range entries {
		if entry.Kind == HistoryKindException {
			mandatory[index] = struct{}{}
		}
	}
	for index := range mandatory {
		keep[index] = true
	}

	if len(mandatory) < limit {
		candidates := make([]int, 0, total-len(mandatory))
		for index := range entries {
			if _, required := mandatory[index]; !required {
				candidates = append(candidates, index)
			}
		}
		need := limit - len(mandatory)
		for _, index := range selectCompressionIndices(candidates, need) {
			keep[index] = true
		}
	} else {
		keep = make([]bool, total)
		mandatoryIndices := make([]int, 0, len(mandatory))
		for index := range mandatory {
			mandatoryIndices = append(mandatoryIndices, index)
		}
		sort.Ints(mandatoryIndices)
		for _, index := range selectCompressionIndices(mandatoryIndices, limit) {
			keep[index] = true
		}
	}

	compacted := make([]HistoryEntry, 0, limit)
	for index, entry := range entries {
		if keep[index] {
			compacted = append(compacted, entry)
		}
	}
	return compacted
}

func selectCompressionIndices(candidates []int, need int) []int {
	if need <= 0 || len(candidates) == 0 {
		return nil
	}
	if need >= len(candidates) {
		return append([]int(nil), candidates...)
	}
	selected := make([]int, 0, need)
	used := make(map[int]struct{}, need)
	for position := 0; position < need; position++ {
		var index int
		if need == 1 {
			index = candidates[len(candidates)/2]
		} else {
			candidatePosition := int(float64(position)*float64(len(candidates)-1)/float64(need-1) + 0.5)
			index = candidates[candidatePosition]
		}
		if _, exists := used[index]; exists {
			for _, candidate := range candidates {
				if _, taken := used[candidate]; !taken {
					index = candidate
					break
				}
			}
		}
		used[index] = struct{}{}
		selected = append(selected, index)
	}
	sort.Ints(selected)
	return selected
}

func (f *FulfillTraceLedger) appendHistoryLocked(record *shipmentRecord, entry HistoryEntry) {
	record.History = append(record.History, entry)
	record.History = compactHistoryEntries(record.History, f.cfg.MaxHistoryPerShipment)
}

func (f *FulfillTraceLedger) lookupMappingLocked(carrier, code string) (string, bool) {
	codes, ok := f.mappings[strings.TrimSpace(carrier)]
	if !ok {
		return "", false
	}
	node, ok := codes[strings.TrimSpace(code)]
	return node, ok
}

func cloneScanEvents(events []ScanEvent) []ScanEvent {
	if events == nil {
		return nil
	}
	return append([]ScanEvent(nil), events...)
}

func cloneHistoryEntries(entries []HistoryEntry) []HistoryEntry {
	if entries == nil {
		return nil
	}
	return append([]HistoryEntry(nil), entries...)
}

func cloneExceptions(exceptions []Exception) []Exception {
	if exceptions == nil {
		return nil
	}
	return append([]Exception(nil), exceptions...)
}

func cloneStringMap(input map[string]string) map[string]string {
	if input == nil {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cloneIntStringMap(input map[int]string) map[int]string {
	if input == nil {
		return nil
	}
	output := make(map[int]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cloneStringStringMap(input map[string]map[string]string) map[string]map[string]string {
	if input == nil {
		return nil
	}
	output := make(map[string]map[string]string, len(input))
	for carrier, codes := range input {
		output[carrier] = cloneStringMap(codes)
	}
	return output
}

func (f *FulfillTraceLedger) RegisterShipment(shipmentID, waybill string) (Shipment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	id := strings.TrimSpace(shipmentID)
	newWaybill := strings.TrimSpace(waybill)
	if id == "" {
		return Shipment{}, ErrInvalidShipmentID
	}
	if newWaybill == "" {
		return Shipment{}, ErrInvalidWaybill
	}
	if _, exists := f.shipments[id]; exists {
		return Shipment{}, ErrShipmentExists
	}
	if ownerID, exists := f.waybills[newWaybill]; exists && ownerID != id {
		return Shipment{}, ErrShipmentExists
	}

	record := &shipmentRecord{
		ID:       id,
		Waybill:  newWaybill,
		State:    NodeCreated,
		Seen:     make(map[scanKey]struct{}),
		SeqNodes: make(map[int]string),
	}
	f.shipments[id] = record
	f.waybills[newWaybill] = id
	return shipmentView(record), nil
}

func (f *FulfillTraceLedger) TransferWaybill(shipmentID, newWaybill string) (Shipment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	id := strings.TrimSpace(shipmentID)
	nextWaybill := strings.TrimSpace(newWaybill)
	if id == "" {
		return Shipment{}, ErrInvalidShipmentID
	}
	record, exists := f.shipments[id]
	if !exists {
		return Shipment{}, ErrShipmentNotFound
	}
	if nextWaybill == "" {
		return Shipment{}, ErrInvalidWaybill
	}
	if record.Waybill == nextWaybill {
		return shipmentView(record), nil
	}
	if ownerID, exists := f.waybills[nextWaybill]; exists && ownerID != id {
		return Shipment{}, ErrShipmentExists
	}

	delete(f.waybills, record.Waybill)
	record.Waybill = nextWaybill
	f.waybills[nextWaybill] = id
	return shipmentView(record), nil
}

func (f *FulfillTraceLedger) ApplyScan(shipmentID string, scan ScanEvent) (ScanResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	id := strings.TrimSpace(shipmentID)
	record, exists := f.shipments[id]
	if !exists {
		return ScanResult{}, ErrShipmentNotFound
	}
	if scan.NodeSeq <= 0 {
		return ScanResult{}, ErrInvalidNodeSeq
	}
	if scan.OccurredAt.IsZero() {
		return ScanResult{}, ErrInvalidScanTime
	}

	key := scanDedupKey(scan)
	if _, duplicate := record.Seen[key]; duplicate {
		return ScanResult{State: record.State, Duplicate: true}, nil
	}
	return f.foldScanLocked(record, scan, key)
}

func (f *FulfillTraceLedger) foldScanLocked(record *shipmentRecord, scan ScanEvent, key scanKey) (ScanResult, error) {
	scanWaybill := strings.TrimSpace(scan.Waybill)
	if scanWaybill != "" && scanWaybill != record.Waybill {
		record.Seen[key] = struct{}{}
		f.appendHistoryLocked(record, HistoryEntry{
			Kind:       HistoryKindScan,
			Node:       record.State,
			NodeSeq:    scan.NodeSeq,
			OccurredAt: key.At,
			Ref:        scanWaybill,
			Ignored:    true,
		})
		return ScanResult{State: record.State, Ignored: true}, nil
	}

	node, mapped := f.lookupMappingLocked(scan.Carrier, scan.Code)
	if !mapped {
		if len(record.Pending) >= f.cfg.MaxQuarantinePerShipment {
			return ScanResult{}, ErrQuarantineLimit
		}
		record.Pending = append(record.Pending, scan)
		record.Seen[key] = struct{}{}
		return ScanResult{State: record.State, PendingMapping: true}, nil
	}

	return f.foldMappedScanLocked(record, scan, key, node), nil
}

func (f *FulfillTraceLedger) foldMappedScanLocked(record *shipmentRecord, scan ScanEvent, key scanKey, node string) ScanResult {
	record.Seen[key] = struct{}{}
	if scan.NodeSeq > record.LastSeq {
		record.LastSeq = scan.NodeSeq
	}

	if record.State == NodeDelivered {
		f.appendHistoryLocked(record, HistoryEntry{
			Kind:       HistoryKindScan,
			Node:       node,
			NodeSeq:    scan.NodeSeq,
			OccurredAt: key.At,
			Ref:        scan.Code,
			Ignored:    true,
		})
		return ScanResult{State: NodeDelivered, Ignored: true}
	}

	if ownerNode, exists := record.SeqNodes[scan.NodeSeq]; exists && ownerNode != node {
		f.appendHistoryLocked(record, HistoryEntry{
			Kind:       HistoryKindScan,
			Node:       node,
			NodeSeq:    scan.NodeSeq,
			OccurredAt: key.At,
			Ref:        scan.Code,
			Ignored:    true,
		})
		return ScanResult{State: record.State, Ignored: true}
	}

	if _, exists := record.SeqNodes[scan.NodeSeq]; !exists {
		record.SeqNodes[scan.NodeSeq] = node
	}

	currentRank := standardNodeRank[record.State]
	nextRank := standardNodeRank[node]
	if nextRank > currentRank {
		record.State = node
		f.appendHistoryLocked(record, HistoryEntry{
			Kind:       HistoryKindScan,
			Node:       node,
			NodeSeq:    scan.NodeSeq,
			OccurredAt: key.At,
			Ref:        scan.Code,
			Ignored:    false,
		})
		return ScanResult{State: node, Advanced: true}
	}

	f.appendHistoryLocked(record, HistoryEntry{
		Kind:       HistoryKindScan,
		Node:       node,
		NodeSeq:    scan.NodeSeq,
		OccurredAt: key.At,
		Ref:        scan.Code,
		Ignored:    true,
	})
	return ScanResult{State: record.State, Ignored: true}
}

func (f *FulfillTraceLedger) MapNodeCode(carrier, code, node string) (NodeMapping, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	normalizedCarrier := strings.TrimSpace(carrier)
	normalizedCode := strings.TrimSpace(code)
	normalizedNode := strings.TrimSpace(node)
	if normalizedCarrier == "" {
		return NodeMapping{}, ErrInvalidCarrier
	}
	if normalizedCode == "" {
		return NodeMapping{}, ErrInvalidNode
	}
	if !isValidStandardNode(normalizedNode) {
		return NodeMapping{}, ErrInvalidNode
	}

	codes := f.mappings[normalizedCarrier]
	if codes == nil {
		codes = make(map[string]string)
		f.mappings[normalizedCarrier] = codes
	}
	if _, exists := codes[normalizedCode]; !exists && len(codes) >= f.cfg.MaxMappingsPerCarrier {
		return NodeMapping{}, ErrMappingLimit
	}
	codes[normalizedCode] = normalizedNode
	return NodeMapping{Carrier: normalizedCarrier, Code: normalizedCode, Node: normalizedNode}, nil
}

func (f *FulfillTraceLedger) GetState(shipmentID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	record, exists := f.shipments[strings.TrimSpace(shipmentID)]
	if !exists {
		return "", ErrShipmentNotFound
	}
	return record.State, nil
}

func (f *FulfillTraceLedger) AddException(shipmentID, exceptionID, reason string) (Exception, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	id := strings.TrimSpace(shipmentID)
	exceptionKey := strings.TrimSpace(exceptionID)
	record, exists := f.shipments[id]
	if !exists {
		return Exception{}, ErrShipmentNotFound
	}
	if exceptionKey == "" {
		return Exception{}, ErrInvalidExceptionID
	}
	for _, exception := range record.Exceptions {
		if exception.ID == exceptionKey {
			return Exception{}, ErrExceptionExists
		}
	}

	if record.State == NodeDelivered {
		return Exception{}, ErrTerminalState
	}
	if record.State != NodeInTransit && record.State != NodeOutForDelivery {
		return Exception{}, ErrExceptionState
	}

	openedAt := f.currentTimeLocked()
	exception := Exception{
		ID:         exceptionKey,
		ShipmentID: record.ID,
		Reason:     reason,
		State:      ExceptionStateOpen,
		OpenedAt:   openedAt,
	}
	record.Exceptions = append(record.Exceptions, exception)
	f.appendHistoryLocked(record, HistoryEntry{
		Kind:       HistoryKindException,
		Node:       record.State,
		NodeSeq:    record.LastSeq,
		OccurredAt: openedAt,
		Ref:        exceptionKey,
	})
	return exception, nil
}

func (f *FulfillTraceLedger) ResolveException(shipmentID, exceptionID, note string) (Exception, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	id := strings.TrimSpace(shipmentID)
	exceptionKey := strings.TrimSpace(exceptionID)
	record, exists := f.shipments[id]
	if !exists {
		return Exception{}, ErrShipmentNotFound
	}
	if exceptionKey == "" {
		return Exception{}, ErrInvalidExceptionID
	}

	for index := range record.Exceptions {
		exception := &record.Exceptions[index]
		if exception.ID != exceptionKey {
			continue
		}
		if exception.State == ExceptionStateResolved {
			return Exception{}, ErrExceptionClosed
		}
		exception.State = ExceptionStateResolved
		exception.Note = note
		exception.ClosedAt = f.currentTimeLocked()
		return *exception, nil
	}
	return Exception{}, ErrExceptionNotFound
}

func (f *FulfillTraceLedger) ListHistory(shipmentID string) ([]HistoryEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	record, exists := f.shipments[strings.TrimSpace(shipmentID)]
	if !exists {
		return nil, ErrShipmentNotFound
	}
	history := cloneHistoryEntries(record.History)
	sortHistoryEntries(history)
	return history, nil
}

func (f *FulfillTraceLedger) PendingScans(shipmentID string) []ScanEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	record, exists := f.shipments[strings.TrimSpace(shipmentID)]
	if !exists {
		return nil
	}
	return cloneScanEvents(record.Pending)
}

func (f *FulfillTraceLedger) ReapplyQuarantined(shipmentID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	record, exists := f.shipments[strings.TrimSpace(shipmentID)]
	if !exists {
		return 0, ErrShipmentNotFound
	}

	remaining := make([]ScanEvent, 0, len(record.Pending))
	reapplied := 0
	for _, scan := range record.Pending {
		node, mapped := f.lookupMappingLocked(scan.Carrier, scan.Code)
		if !mapped {
			remaining = append(remaining, scan)
			continue
		}
		key := scanDedupKey(scan)
		f.foldMappedScanLocked(record, scan, key, node)
		reapplied++
	}
	record.Pending = remaining
	return reapplied, nil
}

func (f *FulfillTraceLedger) ExportLedger() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	snapshot := ledgerSnapshot{
		Version:   snapshotVersion,
		Config:    f.cfg,
		Mappings:  cloneStringStringMap(f.mappings),
		Waybills:  cloneStringMap(f.waybills),
		Shipments: make([]shipmentSnapshot, 0, len(f.shipments)),
	}
	shipmentIDs := make([]string, 0, len(f.shipments))
	for id := range f.shipments {
		shipmentIDs = append(shipmentIDs, id)
	}
	sort.Strings(shipmentIDs)

	for _, id := range shipmentIDs {
		record := f.shipments[id]
		shipmentSnapshotData := shipmentSnapshot{
			ID:         record.ID,
			Waybill:    record.Waybill,
			State:      record.State,
			History:    cloneHistoryEntries(record.History),
			Exceptions: cloneExceptions(record.Exceptions),
			Pending:    cloneScanEvents(record.Pending),
			SeqNodes:   cloneIntStringMap(record.SeqNodes),
			LastSeq:    record.LastSeq,
		}
		for key := range record.Seen {
			shipmentSnapshotData.SeenKeys = append(shipmentSnapshotData.SeenKeys, scanKeySnapshot{
				Seq: key.Seq,
				At:  key.At,
			})
		}
		sort.Slice(shipmentSnapshotData.SeenKeys, func(i, j int) bool {
			if shipmentSnapshotData.SeenKeys[i].Seq != shipmentSnapshotData.SeenKeys[j].Seq {
				return shipmentSnapshotData.SeenKeys[i].Seq < shipmentSnapshotData.SeenKeys[j].Seq
			}
			return shipmentSnapshotData.SeenKeys[i].At.Before(shipmentSnapshotData.SeenKeys[j].At)
		})
		snapshot.Shipments = append(snapshot.Shipments, shipmentSnapshotData)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("export fulfill trace ledger: %w", err)
	}
	return data, nil
}

func (f *FulfillTraceLedger) RestoreLedger(data []byte) error {
	var snapshot ledgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateLedgerSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureInitializedLocked()

	restoredShipments := make(map[string]*shipmentRecord, len(snapshot.Shipments))
	for _, shipmentData := range snapshot.Shipments {
		record := &shipmentRecord{
			ID:         shipmentData.ID,
			Waybill:    shipmentData.Waybill,
			State:      shipmentData.State,
			History:    cloneHistoryEntries(shipmentData.History),
			Exceptions: cloneExceptions(shipmentData.Exceptions),
			Pending:    cloneScanEvents(shipmentData.Pending),
			Seen:       make(map[scanKey]struct{}, len(shipmentData.SeenKeys)),
			SeqNodes:   cloneIntStringMap(shipmentData.SeqNodes),
			LastSeq:    shipmentData.LastSeq,
		}
		for _, key := range shipmentData.SeenKeys {
			record.Seen[scanKey{Seq: key.Seq, At: key.At.UTC()}] = struct{}{}
		}
		sortHistoryEntries(record.History)
		record.History = compactHistoryEntries(record.History, f.cfg.MaxHistoryPerShipment)
		restoredShipments[record.ID] = record
	}

	f.mappings = cloneStringStringMap(snapshot.Mappings)
	f.waybills = cloneStringMap(snapshot.Waybills)
	f.shipments = restoredShipments
	return nil
}

func validateLedgerSnapshot(snapshot *ledgerSnapshot) error {
	if snapshot == nil || snapshot.Version != snapshotVersion {
		return fmt.Errorf("unsupported snapshot version")
	}
	cfg := normalizeLedgerConfig(snapshot.Config)
	for carrier, codes := range snapshot.Mappings {
		if strings.TrimSpace(carrier) == "" {
			return fmt.Errorf("empty carrier")
		}
		if len(codes) > cfg.MaxMappingsPerCarrier {
			return fmt.Errorf("mapping cap exceeded")
		}
		for code, node := range codes {
			if strings.TrimSpace(code) == "" || !isValidStandardNode(node) {
				return fmt.Errorf("invalid mapping")
			}
		}
	}

	shipmentIDs := make(map[string]struct{}, len(snapshot.Shipments))
	waybillOwners := make(map[string]string, len(snapshot.Shipments))
	for _, shipmentData := range snapshot.Shipments {
		if strings.TrimSpace(shipmentData.ID) == "" || strings.TrimSpace(shipmentData.Waybill) == "" {
			return fmt.Errorf("invalid shipment identity")
		}
		if !isValidStandardNode(shipmentData.State) {
			return fmt.Errorf("invalid shipment state")
		}
		if _, exists := shipmentIDs[shipmentData.ID]; exists {
			return fmt.Errorf("duplicate shipment id")
		}
		shipmentIDs[shipmentData.ID] = struct{}{}
		if ownerID, exists := waybillOwners[shipmentData.Waybill]; exists && ownerID != shipmentData.ID {
			return fmt.Errorf("duplicate waybill")
		}
		waybillOwners[shipmentData.Waybill] = shipmentData.ID

		if len(shipmentData.Pending) > cfg.MaxQuarantinePerShipment {
			return fmt.Errorf("quarantine cap exceeded")
		}
		for _, scan := range shipmentData.Pending {
			if scan.NodeSeq <= 0 || scan.OccurredAt.IsZero() {
				return fmt.Errorf("invalid pending scan")
			}
		}

		exceptionIDs := make(map[string]struct{}, len(shipmentData.Exceptions))
		for _, exception := range shipmentData.Exceptions {
			if exception.ID == "" || exception.ShipmentID != shipmentData.ID {
				return fmt.Errorf("invalid exception")
			}
			if exception.State != ExceptionStateOpen && exception.State != ExceptionStateResolved {
				return fmt.Errorf("invalid exception state")
			}
			if _, exists := exceptionIDs[exception.ID]; exists {
				return fmt.Errorf("duplicate exception")
			}
			exceptionIDs[exception.ID] = struct{}{}
		}

		for _, entry := range shipmentData.History {
			if entry.Kind != HistoryKindScan && entry.Kind != HistoryKindException {
				return fmt.Errorf("invalid history kind")
			}
			if entry.OccurredAt.IsZero() {
				return fmt.Errorf("invalid history time")
			}
			if entry.Node != "" && !isValidStandardNode(entry.Node) {
				return fmt.Errorf("invalid history node")
			}
		}

		for seq, node := range shipmentData.SeqNodes {
			if seq <= 0 || !isValidStandardNode(node) {
				return fmt.Errorf("invalid sequence node")
			}
		}
	}

	for waybill, shipmentID := range snapshot.Waybills {
		ownerID, exists := waybillOwners[waybill]
		if !exists || ownerID != shipmentID {
			return fmt.Errorf("inconsistent waybill index")
		}
	}
	return nil
}
