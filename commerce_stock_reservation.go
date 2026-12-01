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
	ErrInvalidReservation  = errors.New("invalid reservation request")
	ErrReservationExists   = errors.New("reservation already exists")
	ErrReservationNotFound = errors.New("reservation not found")
	ErrReservationState    = errors.New("reservation state conflict")
	ErrReservationExpired  = errors.New("reservation has expired")
	ErrReservationLimit    = errors.New("pending reservation limit reached")
	ErrInvalidQuantity     = errors.New("invalid quantity")
	ErrQuantityLimit       = errors.New("quantity exceeds per-reservation limit")
	ErrOverConfirm         = errors.New("confirm quantity exceeds reserved quantity")
	ErrInvalidTTL          = errors.New("invalid reservation ttl")
	ErrInvalidStock        = errors.New("invalid stock quantity")
	ErrStockNotFound       = errors.New("sku stock not found")
	ErrStockBelowCommitted = errors.New("stock would drop below reserved and sold")
	ErrInsufficientStock   = errors.New("insufficient available stock")
	ErrBadSnapshot         = errors.New("malformed reservation snapshot")
)

// Reservation states.
const (
	ReservationStateActive    = "active"
	ReservationStateConfirmed = "confirmed"
	ReservationStateReleased  = "released"
	ReservationStateExpired   = "expired"
)

// ReservationConfig carries the hard limits of the stock ledger.
type ReservationConfig struct {
	MaxPendingPerSKU          int
	MaxQuantityPerReservation int
	DefaultTTL                time.Duration
	MaxTTL                    time.Duration
}

// StockLevel is the committed stock picture of one SKU.
type StockLevel struct {
	SKU       string
	OnHand    int
	Reserved  int
	Sold      int
	Available int
}

// Occupancy aggregates the open reservations of one SKU.
type Occupancy struct {
	SKU              string
	OnHand           int
	PendingCount     int
	ReservedQuantity int
	SoldQuantity     int
	Available        int
}

// Reservation is one stock hold owned by an order.
type Reservation struct {
	ID        string
	SKU       string
	OrderID   string
	Reserved  int
	Confirmed int
	State     string
	CreatedAt time.Time
	ExpiresAt time.Time
	UpdatedAt time.Time
}

// ReserveRequest is the payload used to create one reservation.
type ReserveRequest struct {
	ID       string
	SKU      string
	OrderID  string
	Quantity int
	TTL      time.Duration
}

type skuStock struct {
	OnHand int
	Sold   int
}

type snapshotStock struct {
	OnHand int `json:"on_hand"`
	Sold   int `json:"sold"`
}

type snapshotLedger struct {
	Version      int                      `json:"version"`
	Seq          int                      `json:"seq"`
	Stocks       map[string]snapshotStock `json:"stocks"`
	Reservations map[string]Reservation   `json:"reservations"`
}

// CommerceStockReservation owns SKU stock, reservations and expiry.
type CommerceStockReservation struct {
	mu sync.Mutex

	cfg          ReservationConfig
	now          time.Time
	seq          int
	stocks       map[string]skuStock
	reservations map[string]Reservation
}

// NewCommerceStockReservation builds an empty ledger with the given limits.
func NewCommerceStockReservation(cfg ReservationConfig) *CommerceStockReservation {
	if cfg.MaxPendingPerSKU <= 0 {
		cfg.MaxPendingPerSKU = 100
	}
	if cfg.MaxQuantityPerReservation <= 0 {
		cfg.MaxQuantityPerReservation = 100
	}
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = 15 * time.Minute
	}
	if cfg.MaxTTL <= 0 {
		cfg.MaxTTL = 24 * time.Hour
	}
	return &CommerceStockReservation{
		cfg:          cfg,
		now:          time.Now(),
		stocks:       make(map[string]skuStock),
		reservations: make(map[string]Reservation),
	}
}

// Config returns the limits the ledger was built with.
func (c *CommerceStockReservation) Config() ReservationConfig {
	return c.cfg
}

// SetNow fixes the clock used for reservation expiry.
func (c *CommerceStockReservation) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

// stockLevelLocked builds the conserved stock picture. The caller must hold c.mu.
func (c *CommerceStockReservation) stockLevelLocked(sku string) StockLevel {
	stock := c.stocks[sku]
	level := StockLevel{
		SKU:    sku,
		OnHand: stock.OnHand,
		Sold:   stock.Sold,
	}
	for _, reservation := range c.reservations {
		if reservation.SKU != sku || reservation.State != ReservationStateActive {
			continue
		}
		level.Reserved += reservation.Reserved
	}
	level.Available = level.OnHand - level.Reserved - level.Sold
	return level
}

func (c *CommerceStockReservation) markExpiredLocked(id string, reservation Reservation, now time.Time) Reservation {
	reservation.State = ReservationStateExpired
	reservation.Reserved = 0
	reservation.UpdatedAt = now
	c.reservations[id] = reservation
	return reservation
}

// expireMatchingLocked reclaims due active reservations. An empty sku means every SKU.
// The caller must hold c.mu.
func (c *CommerceStockReservation) expireMatchingLocked(now time.Time, sku string) int {
	reclaimed := 0
	for id, reservation := range c.reservations {
		if reservation.State != ReservationStateActive {
			continue
		}
		if sku != "" && reservation.SKU != sku {
			continue
		}
		if reservation.ExpiresAt.After(now) {
			continue
		}
		c.markExpiredLocked(id, reservation, now)
		reclaimed++
	}
	return reclaimed
}

func (c *CommerceStockReservation) expireSKULocked(sku string, now time.Time) int {
	return c.expireMatchingLocked(now, sku)
}

// SetStock replaces the on-hand quantity of one SKU.
func (c *CommerceStockReservation) SetStock(sku string, onHand int) (StockLevel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlankIdentifier(sku) || onHand < 0 {
		return StockLevel{}, ErrInvalidStock
	}

	now := c.now
	c.expireSKULocked(sku, now)

	stock := c.stocks[sku]
	committed := stock.Sold
	for _, reservation := range c.reservations {
		if reservation.SKU == sku && reservation.State == ReservationStateActive {
			committed += reservation.Reserved
		}
	}
	if onHand < committed {
		return StockLevel{}, ErrStockBelowCommitted
	}

	stock.OnHand = onHand
	c.stocks[sku] = stock
	return c.stockLevelLocked(sku), nil
}

// StockOf returns the committed stock picture of one SKU.
func (c *CommerceStockReservation) StockOf(sku string) (StockLevel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.stocks[sku]; !ok {
		return StockLevel{}, ErrStockNotFound
	}
	c.expireSKULocked(sku, c.now)
	return c.stockLevelLocked(sku), nil
}

// Available returns the sellable quantity of one SKU.
func (c *CommerceStockReservation) Available(sku string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.stocks[sku]; !ok {
		return 0, ErrStockNotFound
	}
	c.expireSKULocked(sku, c.now)
	return c.stockLevelLocked(sku).Available, nil
}

// Reserve creates one stock hold after checking quantity and availability.
func (c *CommerceStockReservation) Reserve(req ReserveRequest) (Reservation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlankIdentifier(req.ID) || isBlankIdentifier(req.SKU) || isBlankIdentifier(req.OrderID) {
		return Reservation{}, ErrInvalidReservation
	}
	if req.Quantity <= 0 {
		return Reservation{}, ErrInvalidQuantity
	}
	if req.Quantity > c.cfg.MaxQuantityPerReservation {
		return Reservation{}, ErrQuantityLimit
	}

	ttl := req.TTL
	if ttl == 0 {
		ttl = c.cfg.DefaultTTL
	}
	if ttl < 0 || ttl > c.cfg.MaxTTL {
		return Reservation{}, ErrInvalidTTL
	}
	if _, exists := c.reservations[req.ID]; exists {
		return Reservation{}, ErrReservationExists
	}
	if _, ok := c.stocks[req.SKU]; !ok {
		return Reservation{}, ErrStockNotFound
	}

	now := c.now
	c.expireSKULocked(req.SKU, now)

	level := c.stockLevelLocked(req.SKU)
	if req.Quantity > level.Available {
		return Reservation{}, ErrInsufficientStock
	}

	pendingCount := 0
	for _, reservation := range c.reservations {
		if reservation.SKU == req.SKU && reservation.State == ReservationStateActive {
			pendingCount++
		}
	}
	if pendingCount >= c.cfg.MaxPendingPerSKU {
		return Reservation{}, ErrReservationLimit
	}

	reservation := Reservation{
		ID:        req.ID,
		SKU:       req.SKU,
		OrderID:   req.OrderID,
		Reserved:  req.Quantity,
		Confirmed: 0,
		State:     ReservationStateActive,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
		UpdatedAt: now,
	}
	c.reservations[req.ID] = reservation
	c.seq++
	return reservation, nil
}

// Confirm converts part of one reservation into sold quantity.
func (c *CommerceStockReservation) Confirm(reservationID string, quantity int) (Reservation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now
	reservation, ok := c.reservations[reservationID]
	if !ok {
		return Reservation{}, ErrReservationNotFound
	}

	if reservation.State == ReservationStateActive && !reservation.ExpiresAt.After(now) {
		reservation = c.markExpiredLocked(reservationID, reservation, now)
		return reservation, ErrReservationExpired
	}
	if reservation.State == ReservationStateExpired {
		return reservation, ErrReservationExpired
	}
	if quantity <= 0 {
		return reservation, ErrInvalidQuantity
	}
	if quantity > reservation.Reserved {
		return reservation, ErrOverConfirm
	}

	stock := c.stocks[reservation.SKU]
	stock.Sold += quantity
	c.stocks[reservation.SKU] = stock

	reservation.Reserved -= quantity
	reservation.Confirmed += quantity
	reservation.UpdatedAt = now
	if reservation.Reserved == 0 {
		reservation.State = ReservationStateConfirmed
	}
	c.reservations[reservationID] = reservation
	return reservation, nil
}

// ConfirmAll converts the whole remaining hold into sold quantity.
func (c *CommerceStockReservation) ConfirmAll(reservationID string) (Reservation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now
	reservation, ok := c.reservations[reservationID]
	if !ok {
		return Reservation{}, ErrReservationNotFound
	}

	if reservation.State == ReservationStateActive && !reservation.ExpiresAt.After(now) {
		reservation = c.markExpiredLocked(reservationID, reservation, now)
		return reservation, ErrReservationExpired
	}
	if reservation.State == ReservationStateExpired {
		return reservation, ErrReservationExpired
	}
	if reservation.State != ReservationStateActive {
		return reservation, ErrReservationState
	}
	if reservation.Reserved <= 0 {
		return reservation, ErrOverConfirm
	}

	quantity := reservation.Reserved
	stock := c.stocks[reservation.SKU]
	stock.Sold += quantity
	c.stocks[reservation.SKU] = stock

	reservation.Confirmed += quantity
	reservation.Reserved = 0
	reservation.State = ReservationStateConfirmed
	reservation.UpdatedAt = now
	c.reservations[reservationID] = reservation
	return reservation, nil
}

// Release returns the remaining hold of one reservation to available stock.
func (c *CommerceStockReservation) Release(reservationID string) (Reservation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now
	reservation, ok := c.reservations[reservationID]
	if !ok {
		return Reservation{}, ErrReservationNotFound
	}

	if reservation.State == ReservationStateActive && !reservation.ExpiresAt.After(now) {
		reservation = c.markExpiredLocked(reservationID, reservation, now)
		return reservation, ErrReservationExpired
	}
	if reservation.State == ReservationStateExpired {
		return reservation, ErrReservationExpired
	}
	if reservation.State != ReservationStateActive {
		return reservation, ErrReservationState
	}

	reservation.Reserved = 0
	reservation.State = ReservationStateReleased
	reservation.UpdatedAt = now
	c.reservations[reservationID] = reservation
	return reservation, nil
}

// ReservationByID returns one reservation.
func (c *CommerceStockReservation) ReservationByID(reservationID string) (Reservation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	reservation, ok := c.reservations[reservationID]
	return reservation, ok
}

// ReservationsByOrder returns the reservations of one order ordered by identifier.
func (c *CommerceStockReservation) ReservationsByOrder(orderID string) []Reservation {
	c.mu.Lock()
	defer c.mu.Unlock()

	reservations := make([]Reservation, 0)
	for _, reservation := range c.reservations {
		if reservation.OrderID == orderID {
			reservations = append(reservations, reservation)
		}
	}
	sort.Slice(reservations, func(i, j int) bool {
		return reservations[i].ID < reservations[j].ID
	})
	return reservations
}

// ExpireDue releases every hold whose deadline is not after the given time.
func (c *CommerceStockReservation) ExpireDue(now time.Time) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.expireMatchingLocked(now, ""), nil
}

// OccupancyOf reports open reservation counts and quantities of one SKU.
func (c *CommerceStockReservation) OccupancyOf(sku string) (Occupancy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.stocks[sku]; !ok {
		return Occupancy{}, ErrStockNotFound
	}
	c.expireSKULocked(sku, c.now)

	level := c.stockLevelLocked(sku)
	occupancy := Occupancy{
		SKU:              sku,
		OnHand:           level.OnHand,
		ReservedQuantity: level.Reserved,
		SoldQuantity:     level.Sold,
		Available:        level.Available,
	}
	for _, reservation := range c.reservations {
		if reservation.SKU == sku && reservation.State == ReservationStateActive {
			occupancy.PendingCount++
		}
	}
	return occupancy, nil
}

// Snapshot serialises stock, reservations and the identifier sequence.
func (c *CommerceStockReservation) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := snapshotLedger{
		Version:      1,
		Seq:          c.seq,
		Stocks:       make(map[string]snapshotStock, len(c.stocks)),
		Reservations: make(map[string]Reservation, len(c.reservations)),
	}
	for sku, stock := range c.stocks {
		snapshot.Stocks[sku] = snapshotStock{OnHand: stock.OnHand, Sold: stock.Sold}
	}
	for id, reservation := range c.reservations {
		snapshot.Reservations[id] = reservation
	}
	return json.Marshal(snapshot)
}

// Restore replaces the ledger content with a snapshot payload.
func (c *CommerceStockReservation) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var snapshot snapshotLedger
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 1 || snapshot.Stocks == nil || snapshot.Reservations == nil {
		return ErrBadSnapshot
	}

	stocks := make(map[string]skuStock, len(snapshot.Stocks))
	for sku, stock := range snapshot.Stocks {
		if isBlankIdentifier(sku) || stock.OnHand < 0 || stock.Sold < 0 {
			return ErrBadSnapshot
		}
		stocks[sku] = skuStock{OnHand: stock.OnHand, Sold: stock.Sold}
	}

	reservations := make(map[string]Reservation, len(snapshot.Reservations))
	soldBySKU := make(map[string]int)
	reservedBySKU := make(map[string]int)
	for id, reservation := range snapshot.Reservations {
		if id == "" || reservation.ID != id || isBlankIdentifier(reservation.SKU) || isBlankIdentifier(reservation.OrderID) {
			return ErrBadSnapshot
		}
		if reservation.Reserved < 0 || reservation.Confirmed < 0 {
			return ErrBadSnapshot
		}
		if _, ok := stocks[reservation.SKU]; !ok {
			return ErrBadSnapshot
		}

		switch reservation.State {
		case ReservationStateActive:
			if reservation.Reserved <= 0 || reservation.CreatedAt.IsZero() || reservation.ExpiresAt.IsZero() {
				return ErrBadSnapshot
			}
			reservedBySKU[reservation.SKU] += reservation.Reserved
		case ReservationStateConfirmed:
			if reservation.Reserved != 0 || reservation.Confirmed <= 0 {
				return ErrBadSnapshot
			}
		case ReservationStateReleased, ReservationStateExpired:
			if reservation.Reserved != 0 {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}

		soldBySKU[reservation.SKU] += reservation.Confirmed
		reservations[id] = reservation
	}

	for sku, stock := range stocks {
		if stock.Sold != soldBySKU[sku] {
			return ErrBadSnapshot
		}
		if stock.OnHand < reservedBySKU[sku]+stock.Sold {
			return ErrBadSnapshot
		}
	}

	c.stocks = stocks
	c.reservations = reservations
	c.seq = snapshot.Seq
	return nil
}
