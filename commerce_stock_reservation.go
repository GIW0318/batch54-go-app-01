package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// SetStock replaces the on-hand quantity of one SKU.
func (c *CommerceStockReservation) SetStock(sku string, onHand int) (StockLevel, error) {
	return StockLevel{}, errNotImplemented
}

// StockOf returns the committed stock picture of one SKU.
func (c *CommerceStockReservation) StockOf(sku string) (StockLevel, error) {
	return StockLevel{}, errNotImplemented
}

// Available returns the sellable quantity of one SKU.
func (c *CommerceStockReservation) Available(sku string) (int, error) {
	return 0, errNotImplemented
}

// Reserve creates one stock hold after checking quantity and availability.
func (c *CommerceStockReservation) Reserve(req ReserveRequest) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// Confirm converts part of one reservation into sold quantity.
func (c *CommerceStockReservation) Confirm(reservationID string, quantity int) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// ConfirmAll converts the whole remaining hold into sold quantity.
func (c *CommerceStockReservation) ConfirmAll(reservationID string) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// Release returns the remaining hold of one reservation to available stock.
func (c *CommerceStockReservation) Release(reservationID string) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// ReservationByID returns one reservation.
func (c *CommerceStockReservation) ReservationByID(reservationID string) (Reservation, bool) {
	return Reservation{}, false
}

// ReservationsByOrder returns the reservations of one order ordered by identifier.
func (c *CommerceStockReservation) ReservationsByOrder(orderID string) []Reservation {
	return nil
}

// ExpireDue releases every hold whose deadline is not after the given time.
func (c *CommerceStockReservation) ExpireDue(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// OccupancyOf reports open reservation counts and quantities of one SKU.
func (c *CommerceStockReservation) OccupancyOf(sku string) (Occupancy, error) {
	return Occupancy{}, errNotImplemented
}

// Snapshot serialises stock, reservations and the identifier sequence.
func (c *CommerceStockReservation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (c *CommerceStockReservation) Restore(data []byte) error {
	return errNotImplemented
}
