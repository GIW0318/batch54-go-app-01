package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidCartID        = errors.New("invalid cart id")
	ErrCartExists           = errors.New("cart already exists")
	ErrCartNotFound         = errors.New("cart not found")
	ErrInvalidOwner         = errors.New("invalid cart owner")
	ErrCartStateConflict    = errors.New("cart state conflict")
	ErrInvalidLine          = errors.New("invalid cart line")
	ErrInvalidQuantity      = errors.New("invalid line quantity")
	ErrInvalidPrice         = errors.New("invalid price snapshot")
	ErrLineCap              = errors.New("cart line limit reached")
	ErrLineNotFound         = errors.New("cart line not found")
	ErrPendingLimit         = errors.New("pending line limit reached")
	ErrMergeArgumentInvalid = errors.New("merge arguments invalid")
	ErrBadSnapshot          = errors.New("malformed cart snapshot")
)

// Cart owners.
const (
	CartOwnerAnonymous = "anonymous"
	CartOwnerAccount   = "account"
)

// Cart states.
const (
	CartStateAnonymous = "anonymous"
	CartStateAccount   = "account"
	CartStateMerging   = "merging"
	CartStateMerged    = "merged"
)

// Cart line states.
const (
	LineStateActive  = "active"
	LineStateInvalid = "invalid"
)

// Pending line reasons.
const (
	PendingReasonInvalidLine = "invalid_line"
	PendingReasonQuantityCap = "quantity_cap"
	PendingReasonRowCap      = "row_cap"
)

// CartConfig carries the hard limits of the merge service.
type CartConfig struct {
	MaxLinesPerCart    int
	MaxQuantityPerLine int
	MaxPendingLines    int
}

// PriceSnapshot is the immutable price of one cart line.
type PriceSnapshot struct {
	Version     string `json:"version"`
	AmountCents int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
}

// CartLine is one line of a cart.
type CartLine struct {
	SKU        string        `json:"sku"`
	Quantity   int           `json:"quantity"`
	Price      PriceSnapshot `json:"price"`
	State      string        `json:"state"`
	SourceCart string        `json:"source_cart"`
}

// Cart is one anonymous or account cart.
type Cart struct {
	CartID string     `json:"cart_id"`
	Owner  string     `json:"owner"`
	State  string     `json:"state"`
	Lines  []CartLine `json:"lines"`
}

// PendingLine is one line that could not enter the account cart.
type PendingLine struct {
	SKU          string        `json:"sku"`
	Quantity     int           `json:"quantity"`
	Price        PriceSnapshot `json:"price"`
	Reason       string        `json:"reason"`
	SourceCartID string        `json:"source_cart_id"`
}

// MergeResult is the outcome of one anonymous-to-account merge.
type MergeResult struct {
	AnonymousCartID string        `json:"anonymous_cart_id"`
	AccountCartID   string        `json:"account_cart_id"`
	Lines           []CartLine    `json:"lines"`
	Pending         []PendingLine `json:"pending"`
	RowCount        int           `json:"row_count"`
	TotalCents      int64         `json:"total_cents"`
	Duplicate       bool          `json:"duplicate"`
}

// CartStats summarises one cart.
type CartStats struct {
	RowCount      int
	PendingCount  int
	TotalQuantity int
	TotalCents    int64
}

type lineKey struct {
	SKU          string
	PriceVersion string
}

type mergeKey struct {
	AnonymousCartID string
	AccountCartID   string
}

type snapshotData struct {
	Version int                      `json:"version"`
	Carts   []Cart                   `json:"carts"`
	Pending map[string][]PendingLine `json:"pending"`
	Merges  []MergeResult            `json:"merges"`
}

// CommerceCartMerge owns carts, their lines and merge results.
type CommerceCartMerge struct {
	mu      sync.RWMutex
	cfg     CartConfig
	carts   map[string]Cart
	pending map[string][]PendingLine
	merges  map[mergeKey]MergeResult
}

// NewCommerceCartMerge builds an empty merge service with the given limits.
func NewCommerceCartMerge(cfg CartConfig) *CommerceCartMerge {
	return &CommerceCartMerge{
		cfg:     cfg,
		carts:   make(map[string]Cart),
		pending: make(map[string][]PendingLine),
		merges:  make(map[mergeKey]MergeResult),
	}
}

// Config returns the limits the service was built with.
func (m *CommerceCartMerge) Config() CartConfig {
	return m.cfg
}

// CreateCart creates one anonymous or account cart.
func (m *CommerceCartMerge) CreateCart(cartID, owner string) (Cart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureLocked()

	if strings.TrimSpace(cartID) == "" {
		return Cart{}, ErrInvalidCartID
	}
	if owner != CartOwnerAnonymous && owner != CartOwnerAccount {
		return Cart{}, ErrInvalidOwner
	}
	if _, exists := m.carts[cartID]; exists {
		return Cart{}, ErrCartExists
	}

	state := CartStateAnonymous
	if owner == CartOwnerAccount {
		state = CartStateAccount
	}
	cart := Cart{
		CartID: cartID,
		Owner:  owner,
		State:  state,
		Lines:  []CartLine{},
	}
	m.carts[cartID] = cart
	return cloneCart(cart), nil
}

// PutLine adds or replaces one line identified by SKU and price version.
func (m *CommerceCartMerge) PutLine(cartID, sku string, quantity int, price PriceSnapshot) (Cart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureLocked()

	cart, ok := m.carts[cartID]
	if !ok {
		return Cart{}, ErrCartNotFound
	}
	if !cartEditable(cart) {
		return Cart{}, ErrCartStateConflict
	}
	if strings.TrimSpace(sku) == "" {
		return Cart{}, ErrInvalidLine
	}
	if quantity < 1 || quantity > m.cfg.MaxQuantityPerLine {
		return Cart{}, ErrInvalidQuantity
	}
	if !validPrice(price) {
		return Cart{}, ErrInvalidPrice
	}

	key := lineKey{SKU: sku, PriceVersion: price.Version}
	if index := findLine(cart.Lines, key); index >= 0 {
		cart.Lines[index].Quantity = quantity
		cart.Lines[index].State = LineStateActive
	} else {
		if len(cart.Lines) >= m.cfg.MaxLinesPerCart {
			return Cart{}, ErrLineCap
		}
		cart.Lines = append(cart.Lines, CartLine{
			SKU:        sku,
			Quantity:   quantity,
			Price:      price,
			State:      LineStateActive,
			SourceCart: cartID,
		})
	}
	m.carts[cartID] = cart
	return cloneCart(cart), nil
}

// MarkLineInvalid flags one line as no longer purchasable.
func (m *CommerceCartMerge) MarkLineInvalid(cartID, sku, priceVersion string) (Cart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureLocked()

	cart, ok := m.carts[cartID]
	if !ok {
		return Cart{}, ErrCartNotFound
	}
	if !cartEditable(cart) {
		return Cart{}, ErrCartStateConflict
	}

	index := findLine(cart.Lines, lineKey{SKU: sku, PriceVersion: priceVersion})
	if index < 0 {
		return Cart{}, ErrLineNotFound
	}
	cart.Lines[index].State = LineStateInvalid
	m.carts[cartID] = cart
	return cloneCart(cart), nil
}

// RemoveLine removes one active line from a cart.
func (m *CommerceCartMerge) RemoveLine(cartID, sku, priceVersion string) (Cart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureLocked()

	cart, ok := m.carts[cartID]
	if !ok {
		return Cart{}, ErrCartNotFound
	}
	if !cartEditable(cart) {
		return Cart{}, ErrCartStateConflict
	}

	index := findLine(cart.Lines, lineKey{SKU: sku, PriceVersion: priceVersion})
	if index < 0 {
		return Cart{}, ErrLineNotFound
	}
	cart.Lines = append(cart.Lines[:index], cart.Lines[index+1:]...)
	m.carts[cartID] = cart
	return cloneCart(cart), nil
}

// Cart returns a snapshot copy of one cart.
func (m *CommerceCartMerge) Cart(cartID string) (Cart, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cart, ok := m.carts[cartID]
	if !ok {
		return Cart{}, false
	}
	return cloneCart(cart), true
}

// MergeAnonymous merges one anonymous cart into one account cart.
func (m *CommerceCartMerge) MergeAnonymous(anonymousCartID, accountCartID string) (MergeResult, error) {
	if strings.TrimSpace(anonymousCartID) == "" ||
		strings.TrimSpace(accountCartID) == "" ||
		anonymousCartID == accountCartID {
		return MergeResult{}, ErrMergeArgumentInvalid
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureLocked()

	anonymous, ok := m.carts[anonymousCartID]
	if !ok {
		return MergeResult{}, ErrCartNotFound
	}
	account, ok := m.carts[accountCartID]
	if !ok {
		return MergeResult{}, ErrCartNotFound
	}
	if anonymous.Owner != CartOwnerAnonymous || account.Owner != CartOwnerAccount {
		return MergeResult{}, ErrMergeArgumentInvalid
	}

	key := mergeKey{AnonymousCartID: anonymousCartID, AccountCartID: accountCartID}
	if stored, exists := m.merges[key]; exists {
		result := cloneMergeResult(stored)
		result.Duplicate = true
		return result, nil
	}
	if anonymous.State != CartStateAnonymous || account.State != CartStateAccount {
		return MergeResult{}, ErrCartStateConflict
	}

	lines, pending, result, err := m.calculateMerge(anonymous, account)
	if err != nil {
		return MergeResult{}, err
	}

	anonymous.State = CartStateMerged
	account.Lines = lines
	result.Duplicate = false
	m.carts[anonymousCartID] = anonymous
	m.carts[accountCartID] = account
	m.pending[accountCartID] = pending
	m.merges[key] = cloneMergeResult(result)
	return cloneMergeResult(result), nil
}

// MergeResultFor returns the stored result of a previous merge.
func (m *CommerceCartMerge) MergeResultFor(anonymousCartID, accountCartID string) (MergeResult, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result, ok := m.merges[mergeKey{
		AnonymousCartID: anonymousCartID,
		AccountCartID:   accountCartID,
	}]
	if !ok {
		return MergeResult{}, false
	}
	return cloneMergeResult(result), true
}

// PendingLines returns the pending lines of one account cart.
func (m *CommerceCartMerge) PendingLines(accountCartID string) ([]PendingLine, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cart, ok := m.carts[accountCartID]
	if !ok {
		return nil, ErrCartNotFound
	}
	if cart.Owner != CartOwnerAccount {
		return nil, ErrInvalidOwner
	}
	return clonePending(m.pending[accountCartID]), nil
}

// ConfirmPending moves part of one pending line into the account cart.
func (m *CommerceCartMerge) ConfirmPending(accountCartID, sku, priceVersion string, quantity int) (Cart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureLocked()

	cart, ok := m.carts[accountCartID]
	if !ok {
		return Cart{}, ErrCartNotFound
	}
	if cart.Owner != CartOwnerAccount {
		return Cart{}, ErrInvalidOwner
	}
	if !cartEditable(cart) {
		return Cart{}, ErrCartStateConflict
	}
	if quantity < 1 || quantity > m.cfg.MaxQuantityPerLine {
		return Cart{}, ErrInvalidQuantity
	}

	pending := m.pending[accountCartID]
	pendingIndex := findPending(pending, lineKey{SKU: sku, PriceVersion: priceVersion})
	if pendingIndex < 0 {
		return Cart{}, ErrLineNotFound
	}
	pendingLine := pending[pendingIndex]
	if quantity > pendingLine.Quantity {
		return Cart{}, ErrInvalidQuantity
	}

	key := lineKey{SKU: sku, PriceVersion: priceVersion}
	if lineIndex := findLine(cart.Lines, key); lineIndex >= 0 {
		if cart.Lines[lineIndex].State == LineStateInvalid {
			cart.Lines[lineIndex].Quantity = quantity
		} else if cart.Lines[lineIndex].Quantity+quantity > m.cfg.MaxQuantityPerLine {
			return Cart{}, ErrInvalidQuantity
		} else {
			cart.Lines[lineIndex].Quantity += quantity
		}
		cart.Lines[lineIndex].State = LineStateActive
	} else {
		if len(cart.Lines) >= m.cfg.MaxLinesPerCart {
			return Cart{}, ErrLineCap
		}
		cart.Lines = append(cart.Lines, CartLine{
			SKU:        pendingLine.SKU,
			Quantity:   quantity,
			Price:      pendingLine.Price,
			State:      LineStateActive,
			SourceCart: pendingLine.SourceCartID,
		})
	}

	if quantity == pendingLine.Quantity {
		pending = append(pending[:pendingIndex], pending[pendingIndex+1:]...)
	} else {
		pending[pendingIndex].Quantity -= quantity
	}
	m.carts[accountCartID] = cart
	m.pending[accountCartID] = pending
	return cloneCart(cart), nil
}

// Stats summarises the lines and pending rows of one cart.
func (m *CommerceCartMerge) Stats(cartID string) (CartStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cart, ok := m.carts[cartID]
	if !ok {
		return CartStats{}, ErrCartNotFound
	}
	stats := CartStats{PendingCount: len(m.pending[cartID])}
	for _, line := range cart.Lines {
		if line.State != LineStateActive {
			continue
		}
		stats.RowCount++
		stats.TotalQuantity += line.Quantity
		stats.TotalCents += int64(line.Quantity) * line.Price.AmountCents
	}
	return stats, nil
}

// Snapshot serialises carts, pending lines and merge results.
func (m *CommerceCartMerge) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cartIDs := make([]string, 0, len(m.carts))
	for cartID := range m.carts {
		cartIDs = append(cartIDs, cartID)
	}
	sort.Strings(cartIDs)

	snapshot := snapshotData{
		Version: 1,
		Carts:   make([]Cart, 0, len(cartIDs)),
		Pending: make(map[string][]PendingLine, len(m.pending)),
		Merges:  make([]MergeResult, 0, len(m.merges)),
	}
	for _, cartID := range cartIDs {
		snapshot.Carts = append(snapshot.Carts, cloneCart(m.carts[cartID]))
	}
	for cartID, pending := range m.pending {
		snapshot.Pending[cartID] = clonePending(pending)
	}

	keys := make([]mergeKey, 0, len(m.merges))
	for key := range m.merges {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].AnonymousCartID != keys[j].AnonymousCartID {
			return keys[i].AnonymousCartID < keys[j].AnonymousCartID
		}
		return keys[i].AccountCartID < keys[j].AccountCartID
	})
	for _, key := range keys {
		snapshot.Merges = append(snapshot.Merges, cloneMergeResult(m.merges[key]))
	}

	return json.Marshal(snapshot)
}

// Restore replaces the service content with a snapshot payload.
func (m *CommerceCartMerge) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}

	carts := make(map[string]Cart, len(snapshot.Carts))
	for _, cart := range snapshot.Carts {
		if !m.validCart(cart) {
			return ErrBadSnapshot
		}
		if _, exists := carts[cart.CartID]; exists {
			return ErrBadSnapshot
		}
		carts[cart.CartID] = cloneCart(cart)
	}

	pending := make(map[string][]PendingLine, len(snapshot.Pending))
	for cartID, lines := range snapshot.Pending {
		cart, ok := carts[cartID]
		if !ok || cart.Owner != CartOwnerAccount {
			return ErrBadSnapshot
		}
		if len(lines) > m.cfg.MaxPendingLines || !m.validPending(lines) {
			return ErrBadSnapshot
		}
		pending[cartID] = clonePending(lines)
	}

	merges := make(map[mergeKey]MergeResult, len(snapshot.Merges))
	for _, result := range snapshot.Merges {
		key := mergeKey{
			AnonymousCartID: result.AnonymousCartID,
			AccountCartID:   result.AccountCartID,
		}
		if _, exists := merges[key]; exists {
			return ErrBadSnapshot
		}
		anonymous, anonOK := carts[result.AnonymousCartID]
		account, accountOK := carts[result.AccountCartID]
		if !anonOK || !accountOK ||
			anonymous.Owner != CartOwnerAnonymous ||
			anonymous.State != CartStateMerged ||
			account.Owner != CartOwnerAccount {
			return ErrBadSnapshot
		}
		if !m.validMergeResult(result) {
			return ErrBadSnapshot
		}
		merges[key] = cloneMergeResult(result)
	}

	for cartID, cart := range carts {
		if cart.Owner == CartOwnerAnonymous && cart.State == CartStateMerged && !m.hasMergeFor(cartID, merges) {
			return ErrBadSnapshot
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.carts = carts
	m.pending = pending
	m.merges = merges
	return nil
}

func (m *CommerceCartMerge) calculateMerge(anonymous, account Cart) ([]CartLine, []PendingLine, MergeResult, error) {
	lines := make([]CartLine, 0, len(account.Lines)+len(anonymous.Lines))
	lineIndex := make(map[lineKey]int, len(account.Lines)+len(anonymous.Lines))
	pending := clonePending(m.pending[account.CartID])

	for _, line := range account.Lines {
		if line.State == LineStateInvalid {
			pending = append(pending, pendingFromLine(line, account.CartID, PendingReasonInvalidLine))
			continue
		}
		key := lineKey{SKU: line.SKU, PriceVersion: line.Price.Version}
		lineIndex[key] = len(lines)
		lines = append(lines, line)
	}

	for _, line := range anonymous.Lines {
		if line.State == LineStateInvalid {
			pending = append(pending, pendingFromLine(line, anonymous.CartID, PendingReasonInvalidLine))
			continue
		}

		key := lineKey{SKU: line.SKU, PriceVersion: line.Price.Version}
		if index, exists := lineIndex[key]; exists {
			totalQuantity := lines[index].Quantity + line.Quantity
			if totalQuantity > m.cfg.MaxQuantityPerLine {
				overflow := totalQuantity - m.cfg.MaxQuantityPerLine
				lines[index].Quantity = m.cfg.MaxQuantityPerLine
				pending = append(pending, PendingLine{
					SKU:          line.SKU,
					Quantity:     overflow,
					Price:        line.Price,
					Reason:       PendingReasonQuantityCap,
					SourceCartID: anonymous.CartID,
				})
			} else {
				lines[index].Quantity = totalQuantity
			}
			continue
		}

		if len(lines) >= m.cfg.MaxLinesPerCart {
			pending = append(pending, pendingFromLine(line, anonymous.CartID, PendingReasonRowCap))
			continue
		}

		mergedLine := line
		mergedLine.State = LineStateActive
		if mergedLine.SourceCart == "" {
			mergedLine.SourceCart = anonymous.CartID
		}
		lineIndex[key] = len(lines)
		lines = append(lines, mergedLine)
	}

	if len(pending) > m.cfg.MaxPendingLines {
		return nil, nil, MergeResult{}, ErrPendingLimit
	}

	result := MergeResult{
		AnonymousCartID: anonymous.CartID,
		AccountCartID:   account.CartID,
		Lines:           cloneLines(lines),
		Pending:         clonePending(pending),
	}
	for _, line := range lines {
		result.RowCount++
		result.TotalCents += int64(line.Quantity) * line.Price.AmountCents
	}
	return lines, pending, result, nil
}

func (m *CommerceCartMerge) validCart(cart Cart) bool {
	if strings.TrimSpace(cart.CartID) == "" {
		return false
	}
	switch cart.Owner {
	case CartOwnerAnonymous:
		if cart.State != CartStateAnonymous && cart.State != CartStateMerged {
			return false
		}
	case CartOwnerAccount:
		if cart.State != CartStateAccount && cart.State != CartStateMerging {
			return false
		}
	default:
		return false
	}
	if len(cart.Lines) > m.cfg.MaxLinesPerCart {
		return false
	}

	seen := make(map[lineKey]struct{}, len(cart.Lines))
	for _, line := range cart.Lines {
		if strings.TrimSpace(line.SKU) == "" ||
			line.Quantity < 1 ||
			line.Quantity > m.cfg.MaxQuantityPerLine ||
			!validPrice(line.Price) ||
			(line.State != LineStateActive && line.State != LineStateInvalid) {
			return false
		}
		key := lineKey{SKU: line.SKU, PriceVersion: line.Price.Version}
		if _, exists := seen[key]; exists {
			return false
		}
		seen[key] = struct{}{}
	}
	return true
}

func (m *CommerceCartMerge) validPending(lines []PendingLine) bool {
	for _, line := range lines {
		if strings.TrimSpace(line.SKU) == "" ||
			line.Quantity < 1 ||
			line.Quantity > m.cfg.MaxQuantityPerLine ||
			!validPrice(line.Price) {
			return false
		}
		switch line.Reason {
		case PendingReasonInvalidLine, PendingReasonQuantityCap, PendingReasonRowCap:
		default:
			return false
		}
	}
	return true
}

func (m *CommerceCartMerge) validMergeResult(result MergeResult) bool {
	if strings.TrimSpace(result.AnonymousCartID) == "" ||
		strings.TrimSpace(result.AccountCartID) == "" ||
		result.AnonymousCartID == result.AccountCartID ||
		result.Duplicate ||
		result.RowCount != len(result.Lines) ||
		len(result.Lines) > m.cfg.MaxLinesPerCart ||
		len(result.Pending) > m.cfg.MaxPendingLines ||
		!m.validPending(result.Pending) {
		return false
	}

	seen := make(map[lineKey]struct{}, len(result.Lines))
	var total int64
	for _, line := range result.Lines {
		if strings.TrimSpace(line.SKU) == "" ||
			line.Quantity < 1 ||
			line.Quantity > m.cfg.MaxQuantityPerLine ||
			line.State != LineStateActive ||
			!validPrice(line.Price) {
			return false
		}
		key := lineKey{SKU: line.SKU, PriceVersion: line.Price.Version}
		if _, exists := seen[key]; exists {
			return false
		}
		seen[key] = struct{}{}
		total += int64(line.Quantity) * line.Price.AmountCents
	}
	return total == result.TotalCents
}

func (m *CommerceCartMerge) hasMergeFor(cartID string, merges map[mergeKey]MergeResult) bool {
	for key := range merges {
		if key.AnonymousCartID == cartID {
			return true
		}
	}
	return false
}

func (m *CommerceCartMerge) ensureLocked() {
	if m.carts == nil {
		m.carts = make(map[string]Cart)
	}
	if m.pending == nil {
		m.pending = make(map[string][]PendingLine)
	}
	if m.merges == nil {
		m.merges = make(map[mergeKey]MergeResult)
	}
}

func cartEditable(cart Cart) bool {
	switch cart.Owner {
	case CartOwnerAnonymous:
		return cart.State == CartStateAnonymous
	case CartOwnerAccount:
		return cart.State == CartStateAccount
	default:
		return false
	}
}

func validPrice(price PriceSnapshot) bool {
	return strings.TrimSpace(price.Version) != "" &&
		price.AmountCents > 0 &&
		strings.TrimSpace(price.Currency) != ""
}

func findLine(lines []CartLine, key lineKey) int {
	for index, line := range lines {
		if line.SKU == key.SKU && line.Price.Version == key.PriceVersion {
			return index
		}
	}
	return -1
}

func findPending(lines []PendingLine, key lineKey) int {
	for index, line := range lines {
		if line.SKU == key.SKU && line.Price.Version == key.PriceVersion {
			return index
		}
	}
	return -1
}

func pendingFromLine(line CartLine, sourceCartID, reason string) PendingLine {
	return PendingLine{
		SKU:          line.SKU,
		Quantity:     line.Quantity,
		Price:        line.Price,
		Reason:       reason,
		SourceCartID: sourceCartID,
	}
}

func cloneCart(cart Cart) Cart {
	cart.Lines = cloneLines(cart.Lines)
	return cart
}

func cloneLines(lines []CartLine) []CartLine {
	if lines == nil {
		return nil
	}
	return append([]CartLine(nil), lines...)
}

func clonePending(lines []PendingLine) []PendingLine {
	if lines == nil {
		return nil
	}
	return append([]PendingLine(nil), lines...)
}

func cloneMergeResult(result MergeResult) MergeResult {
	result.Lines = cloneLines(result.Lines)
	result.Pending = clonePending(result.Pending)
	return result
}
