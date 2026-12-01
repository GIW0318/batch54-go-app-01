package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// CommercePromotionStack evaluates and applies order discount combinations.
type CommercePromotionStack struct {
	cfg PromotionConfig
}

// NewCommercePromotionStack builds an empty stack with the given limits.
func NewCommercePromotionStack(cfg PromotionConfig) *CommercePromotionStack {
	return &CommercePromotionStack{cfg: cfg}
}

// Config returns the limits the stack was built with.
func (s *CommercePromotionStack) Config() PromotionConfig {
	return s.cfg
}

// SetNow moves the clock recorded on plans, applications and refunds.
func (s *CommercePromotionStack) SetNow(now time.Time) {
}

// RegisterCampaign adds one campaign with its group, priority and quota.
func (s *CommercePromotionStack) RegisterCampaign(spec CampaignSpec) error {
	return errNotImplemented
}

// CampaignBalance reports the consumed and remaining quota of a campaign.
func (s *CommercePromotionStack) CampaignBalance(campaignID string) (CampaignBalance, error) {
	return CampaignBalance{}, errNotImplemented
}

// EligibleCampaigns lists the campaign identifiers usable for an order.
func (s *CommercePromotionStack) EligibleCampaigns(order Order) ([]string, error) {
	return nil, errNotImplemented
}

// EvaluateOrder selects the deterministic best combination without consuming quota.
func (s *CommercePromotionStack) EvaluateOrder(order Order) (PromotionPlan, error) {
	return PromotionPlan{}, errNotImplemented
}

// ApplyPlan consumes campaign quota and records the applied combination once.
func (s *CommercePromotionStack) ApplyPlan(orderID, planID string) (AppliedPromotion, error) {
	return AppliedPromotion{}, errNotImplemented
}

// RefundOrder refunds lines and re-evaluates the discount on remaining lines.
func (s *CommercePromotionStack) RefundOrder(orderID string, req RefundRequest) (RefundResult, error) {
	return RefundResult{}, errNotImplemented
}

// OrderState returns the applied combination of one order.
func (s *CommercePromotionStack) OrderState(orderID string) (AppliedPromotion, bool) {
	return AppliedPromotion{}, false
}

// LineAllocations lists the current per line discount of an applied order.
func (s *CommercePromotionStack) LineAllocations(orderID string) ([]LineAllocation, error) {
	return nil, errNotImplemented
}

// ExportState serialises campaigns, plans and applied orders for recovery.
func (s *CommercePromotionStack) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the stack contents with an exported payload.
func (s *CommercePromotionStack) RestoreState(data []byte) error {
	return errNotImplemented
}
