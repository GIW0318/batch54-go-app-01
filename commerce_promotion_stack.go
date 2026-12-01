package task

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCampaign     = errors.New("invalid campaign")
	ErrInvalidGroup        = errors.New("invalid exclusive group")
	ErrInvalidDiscount     = errors.New("invalid discount amount")
	ErrInvalidQuota        = errors.New("invalid campaign quota")
	ErrCampaignExists      = errors.New("campaign already registered")
	ErrCampaignNotFound    = errors.New("campaign not found")
	ErrInvalidOrder        = errors.New("invalid order")
	ErrEmptyOrder          = errors.New("order has no lines")
	ErrInvalidLine         = errors.New("invalid order line")
	ErrPlanNotFound        = errors.New("promotion plan not found")
	ErrOrderApplied        = errors.New("order already applied with another plan")
	ErrQuotaExhausted      = errors.New("campaign quota exhausted")
	ErrOrderNotFound       = errors.New("applied order not found")
	ErrNothingRefunded     = errors.New("no lines requested for refund")
	ErrLineNotFound        = errors.New("order line not found")
	ErrLineAlreadyRefunded = errors.New("order line already refunded")
	ErrBadState            = errors.New("malformed promotion state")
)

// PromotionConfig carries the stacking limit.
type PromotionConfig struct {
	MaxStackLayers int
}

// CampaignSpec is one discount activity with an exclusive group and a quota.
type CampaignSpec struct {
	ID            string
	Group         string
	Priority      int
	DiscountCents int
	MinSpendCents int
	Quota         int
}

// CampaignBalance reports how much of one activity quota is consumed.
type CampaignBalance struct {
	CampaignID string
	Used       int
	Quota      int
	Remaining  int
}

// OrderLine is one billable line of an order.
type OrderLine struct {
	LineID      string
	AmountCents int
}

// Order is the order under evaluation.
type Order struct {
	OrderID string
	Lines   []OrderLine
}

// LineAllocation is the discount assigned to one order line.
type LineAllocation struct {
	LineID        string
	DiscountCents int
}

// PromotionPlan is the deterministic combination selected for an order.
type PromotionPlan struct {
	PlanID             string
	OrderID            string
	Campaigns          []string
	TotalDiscountCents int
	Allocations        []LineAllocation
	EvaluatedAt        time.Time
}

// AppliedPromotion is the applied combination of one order.
type AppliedPromotion struct {
	OrderID            string
	PlanID             string
	Campaigns          []string
	TotalDiscountCents int
	Allocations        []LineAllocation
	RefundedLines      []string
	Reversed           bool
	AppliedAt          time.Time
}

// RefundRequest asks to refund a set of order lines.
type RefundRequest struct {
	LineIDs []string
}

// RefundResult reports the re-evaluated discount after a refund.
type RefundResult struct {
	OrderID            string
	RefundedLines      []string
	RemainingLines     []string
	TotalDiscountCents int
	Allocations        []LineAllocation
	Reversed           bool
	ReturnedQuota      bool
	RefundedAt         time.Time
}

type campaignRecord struct {
	Spec CampaignSpec
	Used int
}

type planRecord struct {
	Plan  PromotionPlan
	Lines []OrderLine
}

type orderRecord struct {
	State             AppliedPromotion
	Initial           AppliedPromotion
	Lines             []OrderLine
	ConsumedCampaigns []string
}

// CommercePromotionStack evaluates and applies order discount combinations.
type CommercePromotionStack struct {
	mu          sync.RWMutex
	cfg         PromotionConfig
	now         time.Time
	nextPlanSeq uint64
	campaigns   map[string]*campaignRecord
	plans       map[string]*planRecord
	orders      map[string]*orderRecord
}

// NewCommercePromotionStack builds an empty stack with the given limits.
func NewCommercePromotionStack(cfg PromotionConfig) *CommercePromotionStack {
	return &CommercePromotionStack{
		cfg:       cfg,
		campaigns: make(map[string]*campaignRecord),
		plans:     make(map[string]*planRecord),
		orders:    make(map[string]*orderRecord),
	}
}

// Config returns the limits the stack was built with.
func (s *CommercePromotionStack) Config() PromotionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// SetNow moves the clock recorded on plans, applications and refunds.
func (s *CommercePromotionStack) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// RegisterCampaign adds one campaign with its group, priority and quota.
func (s *CommercePromotionStack) RegisterCampaign(spec CampaignSpec) error {
	if strings.TrimSpace(spec.ID) == "" {
		return ErrInvalidCampaign
	}
	if strings.TrimSpace(spec.Group) == "" {
		return ErrInvalidGroup
	}
	if spec.DiscountCents <= 0 {
		return ErrInvalidDiscount
	}
	if spec.Quota <= 0 {
		return ErrInvalidQuota
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.campaigns[spec.ID]; exists {
		return ErrCampaignExists
	}
	s.campaigns[spec.ID] = &campaignRecord{Spec: spec}
	return nil
}

// CampaignBalance reports the consumed and remaining quota of a campaign.
func (s *CommercePromotionStack) CampaignBalance(campaignID string) (CampaignBalance, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	campaign, ok := s.campaigns[campaignID]
	if !ok {
		return CampaignBalance{}, ErrCampaignNotFound
	}
	remaining := campaign.Spec.Quota - campaign.Used
	if remaining < 0 {
		remaining = 0
	}
	return CampaignBalance{
		CampaignID: campaignID,
		Used:       campaign.Used,
		Quota:      campaign.Spec.Quota,
		Remaining:  remaining,
	}, nil
}

// EligibleCampaigns lists the campaign identifiers usable for an order.
func (s *CommercePromotionStack) EligibleCampaigns(order Order) ([]string, error) {
	if err := validateOrder(order); err != nil {
		return nil, err
	}
	subtotal := orderSubtotal(order.Lines)

	s.mu.RLock()
	defer s.mu.RUnlock()
	eligible := make([]string, 0, len(s.campaigns))
	for id, campaign := range s.campaigns {
		if campaign.Used >= campaign.Spec.Quota {
			continue
		}
		if subtotal < int64(campaign.Spec.MinSpendCents) {
			continue
		}
		eligible = append(eligible, id)
	}
	sort.Strings(eligible)
	return eligible, nil
}

// EvaluateOrder selects the deterministic best combination without consuming quota.
func (s *CommercePromotionStack) EvaluateOrder(order Order) (PromotionPlan, error) {
	if err := validateOrder(order); err != nil {
		return PromotionPlan{}, err
	}
	subtotal := orderSubtotal(order.Lines)

	s.mu.Lock()
	defer s.mu.Unlock()

	winners := make(map[string]*campaignRecord)
	for _, campaign := range s.campaigns {
		if campaign.Used >= campaign.Spec.Quota {
			continue
		}
		if subtotal < int64(campaign.Spec.MinSpendCents) {
			continue
		}
		if current, ok := winners[campaign.Spec.Group]; !ok || campaignBetter(campaign, current) {
			winners[campaign.Spec.Group] = campaign
		}
	}

	selected := make([]*campaignRecord, 0, len(winners))
	for _, campaign := range winners {
		selected = append(selected, campaign)
	}
	sort.Slice(selected, func(i, j int) bool {
		return campaignStackLess(selected[i], selected[j])
	})
	limit := s.cfg.MaxStackLayers
	if limit < 0 {
		limit = 0
	}
	if len(selected) > limit {
		selected = selected[:limit]
	}

	campaignIDs := make([]string, 0, len(selected))
	var discount int64
	for _, campaign := range selected {
		campaignIDs = append(campaignIDs, campaign.Spec.ID)
		discount += int64(campaign.Spec.DiscountCents)
	}
	if discount > subtotal {
		discount = subtotal
	}
	allocations := allocateDiscount(order.Lines, discount)

	s.nextPlanSeq++
	plan := PromotionPlan{
		PlanID:             fmt.Sprintf("plan-%d", s.nextPlanSeq),
		OrderID:            order.OrderID,
		Campaigns:          campaignIDs,
		TotalDiscountCents: int(discount),
		Allocations:        allocations,
		EvaluatedAt:        s.now,
	}
	s.plans[plan.PlanID] = &planRecord{Plan: clonePlan(plan), Lines: cloneOrderLines(order.Lines)}
	return clonePlan(plan), nil
}

// ApplyPlan consumes campaign quota and records the applied combination once.
func (s *CommercePromotionStack) ApplyPlan(orderID, planID string) (AppliedPromotion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.plans[planID]
	if !ok || record.Plan.OrderID != orderID {
		return AppliedPromotion{}, ErrPlanNotFound
	}
	if existing, found := s.orders[orderID]; found {
		if existing.State.PlanID == planID {
			return cloneApplied(existing.Initial), nil
		}
		return AppliedPromotion{}, ErrOrderApplied
	}

	required := make(map[string]int)
	for _, campaignID := range record.Plan.Campaigns {
		required[campaignID]++
	}
	for campaignID, count := range required {
		campaign, exists := s.campaigns[campaignID]
		if !exists || campaign.Spec.Quota-campaign.Used < count {
			return AppliedPromotion{}, ErrQuotaExhausted
		}
	}
	for campaignID, count := range required {
		s.campaigns[campaignID].Used += count
	}

	applied := AppliedPromotion{
		OrderID:            orderID,
		PlanID:             planID,
		Campaigns:          append([]string(nil), record.Plan.Campaigns...),
		TotalDiscountCents: record.Plan.TotalDiscountCents,
		Allocations:        cloneAllocations(record.Plan.Allocations),
		AppliedAt:          s.now,
	}
	s.orders[orderID] = &orderRecord{
		State:             cloneApplied(applied),
		Initial:           cloneApplied(applied),
		Lines:             cloneOrderLines(record.Lines),
		ConsumedCampaigns: append([]string(nil), record.Plan.Campaigns...),
	}
	return cloneApplied(applied), nil
}

// RefundOrder refunds lines and re-evaluates the discount on remaining lines.
func (s *CommercePromotionStack) RefundOrder(orderID string, req RefundRequest) (RefundResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.orders[orderID]
	if !ok {
		return RefundResult{}, ErrOrderNotFound
	}
	if len(req.LineIDs) == 0 {
		return RefundResult{}, ErrNothingRefunded
	}

	linesByID := make(map[string]OrderLine, len(record.Lines))
	for _, line := range record.Lines {
		linesByID[line.LineID] = line
	}
	refunded := make(map[string]bool, len(record.State.RefundedLines)+len(req.LineIDs))
	for _, lineID := range record.State.RefundedLines {
		refunded[lineID] = true
	}
	requested := make([]string, 0, len(req.LineIDs))
	seen := make(map[string]bool, len(req.LineIDs))
	for _, lineID := range req.LineIDs {
		if seen[lineID] || refunded[lineID] {
			return RefundResult{}, ErrLineAlreadyRefunded
		}
		if _, exists := linesByID[lineID]; !exists {
			return RefundResult{}, ErrLineNotFound
		}
		seen[lineID] = true
		requested = append(requested, lineID)
	}

	for _, lineID := range requested {
		refunded[lineID] = true
	}

	remaining := make([]OrderLine, 0, len(record.Lines)-len(refunded))
	for _, line := range record.Lines {
		if !refunded[line.LineID] {
			remaining = append(remaining, line)
		}
	}
	sort.Slice(remaining, func(i, j int) bool { return remaining[i].LineID < remaining[j].LineID })

	state := cloneApplied(record.State)
	state.RefundedLines = append(state.RefundedLines, requested...)
	result := RefundResult{
		OrderID:        orderID,
		RefundedLines:  append([]string(nil), requested...),
		RemainingLines: orderLineIDs(remaining),
		RefundedAt:     s.now,
	}

	if len(remaining) == 0 {
		s.returnQuota(record.ConsumedCampaigns)
		state.Reversed = true
		state.Campaigns = nil
		state.TotalDiscountCents = 0
		state.Allocations = nil
		record.State = state
		result.Reversed = true
		result.ReturnedQuota = true
		return result, nil
	}

	activeCampaigns := s.activeCampaigns(state.Campaigns, orderSubtotal(remaining))
	var total int64
	activeIDs := make([]string, 0, len(activeCampaigns))
	for _, campaign := range activeCampaigns {
		activeIDs = append(activeIDs, campaign.Spec.ID)
		total += int64(campaign.Spec.DiscountCents)
	}
	if total > orderSubtotal(remaining) {
		total = orderSubtotal(remaining)
	}

	state.Campaigns = activeIDs
	state.TotalDiscountCents = int(total)
	state.Allocations = allocateDiscount(remaining, total)
	record.State = state

	result.TotalDiscountCents = state.TotalDiscountCents
	result.Allocations = cloneAllocations(state.Allocations)
	return result, nil
}

// OrderState returns the applied combination of one order.
func (s *CommercePromotionStack) OrderState(orderID string) (AppliedPromotion, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.orders[orderID]
	if !ok {
		return AppliedPromotion{}, false
	}
	return cloneApplied(record.State), true
}

// LineAllocations lists the current per line discount of an applied order.
func (s *CommercePromotionStack) LineAllocations(orderID string) ([]LineAllocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.orders[orderID]
	if !ok {
		return nil, ErrOrderNotFound
	}
	return cloneAllocations(record.State.Allocations), nil
}

const stateVersion = 1

type campaignExport struct {
	Spec CampaignSpec `json:"spec"`
	Used int          `json:"used"`
}

type planExport struct {
	Plan  PromotionPlan `json:"plan"`
	Lines []OrderLine   `json:"lines"`
}

type orderExport struct {
	State             AppliedPromotion `json:"state"`
	Initial           AppliedPromotion `json:"initial"`
	Lines             []OrderLine      `json:"lines"`
	ConsumedCampaigns []string         `json:"consumed_campaigns"`
}

type stateExport struct {
	Version     int              `json:"version"`
	Now         time.Time        `json:"now"`
	NextPlanSeq uint64           `json:"next_plan_seq"`
	Campaigns   []campaignExport `json:"campaigns"`
	Plans       []planExport     `json:"plans"`
	Orders      []orderExport    `json:"orders"`
}

type encodedState struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// ExportState serialises campaigns, plans and applied orders for recovery.
func (s *CommercePromotionStack) ExportState() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	state := stateExport{
		Version:     stateVersion,
		Now:         s.now,
		NextPlanSeq: s.nextPlanSeq,
		Campaigns:   make([]campaignExport, 0, len(s.campaigns)),
		Plans:       make([]planExport, 0, len(s.plans)),
		Orders:      make([]orderExport, 0, len(s.orders)),
	}
	for _, campaign := range s.campaigns {
		state.Campaigns = append(state.Campaigns, campaignExport{Spec: campaign.Spec, Used: campaign.Used})
	}
	sort.Slice(state.Campaigns, func(i, j int) bool {
		return state.Campaigns[i].Spec.ID < state.Campaigns[j].Spec.ID
	})
	for _, record := range s.plans {
		state.Plans = append(state.Plans, planExport{
			Plan:  clonePlan(record.Plan),
			Lines: cloneOrderLines(record.Lines),
		})
	}
	sort.Slice(state.Plans, func(i, j int) bool {
		return state.Plans[i].Plan.PlanID < state.Plans[j].Plan.PlanID
	})
	for _, record := range s.orders {
		state.Orders = append(state.Orders, orderExport{
			State:             cloneApplied(record.State),
			Initial:           cloneApplied(record.Initial),
			Lines:             cloneOrderLines(record.Lines),
			ConsumedCampaigns: append([]string(nil), record.ConsumedCampaigns...),
		})
	}
	sort.Slice(state.Orders, func(i, j int) bool {
		return state.Orders[i].State.OrderID < state.Orders[j].State.OrderID
	})

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadState
	}
	checksum := sha256.Sum256(payload)
	data, err := json.Marshal(encodedState{
		Payload:  payload,
		Checksum: fmt.Sprintf("%x", checksum),
	})
	if err != nil {
		return nil, ErrBadState
	}
	return data, nil
}

// RestoreState replaces the stack contents with an exported payload.
func (s *CommercePromotionStack) RestoreState(data []byte) error {
	if len(data) == 0 {
		return ErrBadState
	}
	var encoded encodedState
	if err := json.Unmarshal(data, &encoded); err != nil || len(encoded.Payload) == 0 {
		return ErrBadState
	}
	checksum := sha256.Sum256(encoded.Payload)
	if encoded.Checksum != fmt.Sprintf("%x", checksum) {
		return ErrBadState
	}
	var exported stateExport
	if err := json.Unmarshal(encoded.Payload, &exported); err != nil {
		return ErrBadState
	}

	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	campaigns, plans, orders, nextPlanSeq, err := buildRestoredState(exported, cfg)
	if err != nil {
		return ErrBadState
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = exported.Now
	s.nextPlanSeq = nextPlanSeq
	s.campaigns = campaigns
	s.plans = plans
	s.orders = orders
	return nil
}

func validateOrder(order Order) error {
	if strings.TrimSpace(order.OrderID) == "" {
		return ErrInvalidOrder
	}
	if len(order.Lines) == 0 {
		return ErrEmptyOrder
	}
	for _, line := range order.Lines {
		if line.AmountCents <= 0 {
			return ErrInvalidLine
		}
	}
	return nil
}

func orderSubtotal(lines []OrderLine) int64 {
	var total int64
	for _, line := range lines {
		total += int64(line.AmountCents)
	}
	return total
}

func campaignBetter(candidate, current *campaignRecord) bool {
	if candidate.Spec.DiscountCents != current.Spec.DiscountCents {
		return candidate.Spec.DiscountCents > current.Spec.DiscountCents
	}
	if candidate.Spec.Priority != current.Spec.Priority {
		return candidate.Spec.Priority > current.Spec.Priority
	}
	return candidate.Spec.ID < current.Spec.ID
}

func campaignStackLess(left, right *campaignRecord) bool {
	if left.Spec.DiscountCents != right.Spec.DiscountCents {
		return left.Spec.DiscountCents > right.Spec.DiscountCents
	}
	if left.Spec.Priority != right.Spec.Priority {
		return left.Spec.Priority > right.Spec.Priority
	}
	return left.Spec.ID < right.Spec.ID
}

func allocateDiscount(lines []OrderLine, discount int64) []LineAllocation {
	if discount <= 0 || len(lines) == 0 {
		return nil
	}
	ordered := cloneOrderLines(lines)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].LineID < ordered[j].LineID })
	subtotal := orderSubtotal(ordered)
	if subtotal <= 0 {
		return nil
	}
	if discount > subtotal {
		discount = subtotal
	}

	allocations := make([]LineAllocation, len(ordered))
	remainders := make([]int64, len(ordered))
	var allocated int64
	for i, line := range ordered {
		numerator := discount * int64(line.AmountCents)
		base := numerator / subtotal
		allocations[i] = LineAllocation{LineID: line.LineID, DiscountCents: int(base)}
		remainders[i] = numerator % subtotal
		allocated += base
	}

	order := make([]int, len(ordered))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		left := order[i]
		right := order[j]
		if remainders[left] != remainders[right] {
			return remainders[left] > remainders[right]
		}
		return allocations[left].LineID < allocations[right].LineID
	})
	for i := int64(0); i < discount-allocated; i++ {
		idx := order[int(i)%len(order)]
		allocations[idx].DiscountCents++
	}
	return allocations
}

func (s *CommercePromotionStack) activeCampaigns(campaignIDs []string, subtotal int64) []*campaignRecord {
	active := make([]*campaignRecord, 0, len(campaignIDs))
	for _, campaignID := range campaignIDs {
		campaign, ok := s.campaigns[campaignID]
		if !ok {
			continue
		}
		if subtotal < int64(campaign.Spec.MinSpendCents) {
			continue
		}
		active = append(active, campaign)
	}
	sort.Slice(active, func(i, j int) bool { return campaignStackLess(active[i], active[j]) })
	limit := s.cfg.MaxStackLayers
	if limit < 0 {
		limit = 0
	}
	if len(active) > limit {
		active = active[:limit]
	}
	return active
}

func (s *CommercePromotionStack) returnQuota(campaignIDs []string) {
	required := make(map[string]int)
	for _, campaignID := range campaignIDs {
		required[campaignID]++
	}
	for campaignID, count := range required {
		campaign, ok := s.campaigns[campaignID]
		if !ok {
			continue
		}
		campaign.Used -= count
		if campaign.Used < 0 {
			campaign.Used = 0
		}
	}
}

func clonePlan(plan PromotionPlan) PromotionPlan {
	plan.Campaigns = append([]string(nil), plan.Campaigns...)
	plan.Allocations = cloneAllocations(plan.Allocations)
	return plan
}

func cloneApplied(applied AppliedPromotion) AppliedPromotion {
	applied.Campaigns = append([]string(nil), applied.Campaigns...)
	applied.Allocations = cloneAllocations(applied.Allocations)
	applied.RefundedLines = append([]string(nil), applied.RefundedLines...)
	return applied
}

func cloneAllocations(allocations []LineAllocation) []LineAllocation {
	if len(allocations) == 0 {
		return nil
	}
	return append([]LineAllocation(nil), allocations...)
}

func cloneOrderLines(lines []OrderLine) []OrderLine {
	if len(lines) == 0 {
		return nil
	}
	return append([]OrderLine(nil), lines...)
}

func orderLineIDs(lines []OrderLine) []string {
	ids := make([]string, len(lines))
	for i, line := range lines {
		ids[i] = line.LineID
	}
	return ids
}

func buildRestoredState(exported stateExport, cfg PromotionConfig) (map[string]*campaignRecord, map[string]*planRecord, map[string]*orderRecord, uint64, error) {
	if exported.Version != stateVersion {
		return nil, nil, nil, 0, ErrBadState
	}

	campaigns := make(map[string]*campaignRecord, len(exported.Campaigns))
	for _, item := range exported.Campaigns {
		if strings.TrimSpace(item.Spec.ID) == "" || strings.TrimSpace(item.Spec.Group) == "" {
			return nil, nil, nil, 0, ErrBadState
		}
		if item.Spec.DiscountCents <= 0 || item.Spec.Quota <= 0 {
			return nil, nil, nil, 0, ErrBadState
		}
		if item.Used < 0 || item.Used > item.Spec.Quota {
			return nil, nil, nil, 0, ErrBadState
		}
		if _, exists := campaigns[item.Spec.ID]; exists {
			return nil, nil, nil, 0, ErrBadState
		}
		campaigns[item.Spec.ID] = &campaignRecord{Spec: item.Spec, Used: item.Used}
	}

	plans := make(map[string]*planRecord, len(exported.Plans))
	for _, item := range exported.Plans {
		if err := validateRestoredPlan(item, campaigns, cfg); err != nil {
			return nil, nil, nil, 0, err
		}
		if _, exists := plans[item.Plan.PlanID]; exists {
			return nil, nil, nil, 0, ErrBadState
		}
		plans[item.Plan.PlanID] = &planRecord{
			Plan:  clonePlan(item.Plan),
			Lines: cloneOrderLines(item.Lines),
		}
	}

	orders := make(map[string]*orderRecord, len(exported.Orders))
	consumed := make(map[string]int)
	for _, item := range exported.Orders {
		if err := validateRestoredOrder(item, plans); err != nil {
			return nil, nil, nil, 0, err
		}
		if _, exists := orders[item.State.OrderID]; exists {
			return nil, nil, nil, 0, ErrBadState
		}
		orders[item.State.OrderID] = &orderRecord{
			State:             cloneApplied(item.State),
			Initial:           cloneApplied(item.Initial),
			Lines:             cloneOrderLines(item.Lines),
			ConsumedCampaigns: append([]string(nil), item.ConsumedCampaigns...),
		}
		if !item.State.Reversed {
			for _, campaignID := range item.ConsumedCampaigns {
				consumed[campaignID]++
			}
		}
	}
	for campaignID, campaign := range campaigns {
		if campaign.Used != consumed[campaignID] {
			return nil, nil, nil, 0, ErrBadState
		}
	}

	nextPlanSeq := exported.NextPlanSeq
	for planID := range plans {
		if !strings.HasPrefix(planID, "plan-") {
			continue
		}
		value, err := strconv.ParseUint(strings.TrimPrefix(planID, "plan-"), 10, 64)
		if err == nil && value > nextPlanSeq {
			nextPlanSeq = value
		}
	}
	return campaigns, plans, orders, nextPlanSeq, nil
}

func validateRestoredPlan(item planExport, campaigns map[string]*campaignRecord, cfg PromotionConfig) error {
	if strings.TrimSpace(item.Plan.PlanID) == "" || strings.TrimSpace(item.Plan.OrderID) == "" {
		return ErrBadState
	}
	if len(item.Lines) == 0 {
		return ErrBadState
	}
	for _, line := range item.Lines {
		if line.AmountCents <= 0 {
			return ErrBadState
		}
	}
	if item.Plan.TotalDiscountCents < 0 || int64(item.Plan.TotalDiscountCents) > orderSubtotal(item.Lines) {
		return ErrBadState
	}
	if allocationTotal(item.Plan.Allocations) != int64(item.Plan.TotalDiscountCents) {
		return ErrBadState
	}
	if item.Plan.TotalDiscountCents == 0 && len(item.Plan.Allocations) != 0 {
		return ErrBadState
	}

	lineIDs := make(map[string]bool, len(item.Lines))
	for _, line := range item.Lines {
		lineIDs[line.LineID] = true
	}
	for _, allocation := range item.Plan.Allocations {
		if allocation.DiscountCents < 0 || !lineIDs[allocation.LineID] {
			return ErrBadState
		}
	}

	campaignIDs := make(map[string]bool, len(item.Plan.Campaigns))
	groups := make(map[string]bool, len(item.Plan.Campaigns))
	for _, campaignID := range item.Plan.Campaigns {
		campaign, ok := campaigns[campaignID]
		if !ok || campaignIDs[campaignID] || groups[campaign.Spec.Group] {
			return ErrBadState
		}
		campaignIDs[campaignID] = true
		groups[campaign.Spec.Group] = true
	}
	if len(item.Plan.Campaigns) > maxStackLayers(cfg) {
		return ErrBadState
	}
	return nil
}

func validateRestoredOrder(item orderExport, plans map[string]*planRecord) error {
	if strings.TrimSpace(item.State.OrderID) == "" || item.State.OrderID != item.Initial.OrderID {
		return ErrBadState
	}
	planRecord, ok := plans[item.State.PlanID]
	if !ok || item.Initial.PlanID != item.State.PlanID || planRecord.Plan.OrderID != item.State.OrderID {
		return ErrBadState
	}
	plan := planRecord.Plan
	if !sameOrderLines(item.Lines, planRecord.Lines) {
		return ErrBadState
	}
	if item.Initial.Reversed || len(item.Initial.RefundedLines) != 0 {
		return ErrBadState
	}
	if item.Initial.TotalDiscountCents != plan.TotalDiscountCents ||
		!sameStringSlices(item.Initial.Campaigns, plan.Campaigns) ||
		!sameAllocations(item.Initial.Allocations, plan.Allocations) {
		return ErrBadState
	}
	if !sameStringSlices(item.ConsumedCampaigns, plan.Campaigns) {
		return ErrBadState
	}

	lineIDs := make(map[string]bool, len(item.Lines))
	for _, line := range item.Lines {
		lineIDs[line.LineID] = true
	}
	refunded := make(map[string]bool, len(item.State.RefundedLines))
	for _, lineID := range item.State.RefundedLines {
		if !lineIDs[lineID] || refunded[lineID] {
			return ErrBadState
		}
		refunded[lineID] = true
	}
	remaining := make(map[string]bool, len(item.Lines)-len(refunded))
	for lineID := range lineIDs {
		if !refunded[lineID] {
			remaining[lineID] = true
		}
	}

	if item.State.TotalDiscountCents < 0 || allocationTotal(item.State.Allocations) != int64(item.State.TotalDiscountCents) {
		return ErrBadState
	}
	if item.State.TotalDiscountCents == 0 && len(item.State.Allocations) != 0 {
		return ErrBadState
	}
	for _, allocation := range item.State.Allocations {
		if allocation.DiscountCents < 0 || !remaining[allocation.LineID] {
			return ErrBadState
		}
	}

	campaignSet := make(map[string]bool, len(plan.Campaigns))
	for _, campaignID := range plan.Campaigns {
		campaignSet[campaignID] = true
	}
	for _, campaignID := range item.State.Campaigns {
		if !campaignSet[campaignID] {
			return ErrBadState
		}
	}
	if item.State.Reversed {
		if len(remaining) != 0 || item.State.TotalDiscountCents != 0 || len(item.State.Campaigns) != 0 {
			return ErrBadState
		}
	} else {
		if len(remaining) == 0 {
			return ErrBadState
		}
		var subtotal int64
		for _, line := range item.Lines {
			if !refunded[line.LineID] {
				subtotal += int64(line.AmountCents)
			}
		}
		if int64(item.State.TotalDiscountCents) > subtotal {
			return ErrBadState
		}
	}
	return nil
}

func maxStackLayers(cfg PromotionConfig) int {
	if cfg.MaxStackLayers < 0 {
		return 0
	}
	return cfg.MaxStackLayers
}

func allocationTotal(allocations []LineAllocation) int64 {
	var total int64
	for _, allocation := range allocations {
		total += int64(allocation.DiscountCents)
	}
	return total
}

func sameOrderLines(left, right []OrderLine) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sameStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sameAllocations(left, right []LineAllocation) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
