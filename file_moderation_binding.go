package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSubmissionID  = errors.New("invalid submission id")
	ErrInvalidAuthorID      = errors.New("invalid author id")
	ErrInvalidContentDigest = errors.New("invalid content digest")
	ErrNoteTooLong          = errors.New("revision note too long")
	ErrAuthorRevisionLimit  = errors.New("author revision limit reached")
	ErrPendingCaseLimit     = errors.New("pending case limit reached")
	ErrSubmissionNotFound   = errors.New("submission not found")
	ErrRevisionNotFound     = errors.New("revision not found")
	ErrRevisionSuperseded   = errors.New("revision superseded")
	ErrCaseNotFound         = errors.New("moderation case not found")
	ErrInvalidReviewerID    = errors.New("invalid reviewer id")
	ErrCaseState            = errors.New("moderation case state conflict")
	ErrCaseSuperseded       = errors.New("moderation case superseded")
	ErrNotCaseReviewer      = errors.New("reviewer does not own the case")
	ErrInvalidDecision      = errors.New("invalid moderation decision")
	ErrBadSnapshot          = errors.New("malformed moderation snapshot")
)

// Revision states.
const (
	RevisionStatePending    = "pending"
	RevisionStateApproved   = "approved"
	RevisionStateRejected   = "rejected"
	RevisionStateSuperseded = "superseded"
)

// Moderation case states.
const (
	CaseStatePending    = "pending"
	CaseStateInReview   = "in_review"
	CaseStateApproved   = "approved"
	CaseStateRejected   = "rejected"
	CaseStateSuperseded = "superseded"
)

// Decision values accepted by SubmitDecision.
const (
	DecisionApprove = "approve"
	DecisionReject  = "reject"
)

// ModerationConfig carries the hard limits of the moderation service.
type ModerationConfig struct {
	MaxPendingCases     int
	MaxRevisionsPerUser int
	MaxNoteLength       int
}

// Revision is one immutable author revision of a submission.
type Revision struct {
	SubmissionID  string
	Revision      int
	AuthorID      string
	ContentDigest string
	Note          string
	State         string
	SubmittedAt   time.Time
	SupersededAt  time.Time
}

// ModerationCase is the single active review of one revision.
type ModerationCase struct {
	CaseID       string
	SubmissionID string
	Revision     int
	State        string
	ReviewerID   string
	Decision     string
	Reason       string
	OpenedAt     time.Time
	ClaimedAt    time.Time
	DecidedAt    time.Time
	SupersededAt time.Time
}

// Visibility is the content visibility derived from the latest revision.
type Visibility struct {
	SubmissionID string
	Visible      bool
	Revision     int
	CaseID       string
	Reason       string
}

// DecisionReceipt is the audit record of one submitted decision.
type DecisionReceipt struct {
	CaseID       string
	SubmissionID string
	Revision     int
	Decision     string
	Visible      bool
	DecidedAt    time.Time
}

// FileModerationBinding owns submissions, revisions, cases and visibility.
type FileModerationBinding struct {
	mu  sync.Mutex
	cfg ModerationConfig
}

// NewFileModerationBinding builds an empty moderation service with the given limits.
func NewFileModerationBinding(cfg ModerationConfig) *FileModerationBinding {
	return &FileModerationBinding{cfg: cfg}
}

// Config returns the limits the service was built with.
func (b *FileModerationBinding) Config() ModerationConfig {
	return b.cfg
}

// SetNow moves the service clock used for revision and case timestamps.
func (b *FileModerationBinding) SetNow(now time.Time) {
}

// SubmitRevision appends the next revision and opens its pending case.
func (b *FileModerationBinding) SubmitRevision(submissionID, authorID, contentDigest, note string) (Revision, error) {
	return Revision{}, errNotImplemented
}

// OpenCase returns or opens the single active case of one revision.
func (b *FileModerationBinding) OpenCase(submissionID string, revision int) (ModerationCase, error) {
	return ModerationCase{}, errNotImplemented
}

// ClaimCase moves a pending case into review for one reviewer.
func (b *FileModerationBinding) ClaimCase(caseID, reviewerID string) (ModerationCase, error) {
	return ModerationCase{}, errNotImplemented
}

// SubmitDecision records the decision of the case reviewer.
func (b *FileModerationBinding) SubmitDecision(caseID, reviewerID, decision, reason string) (DecisionReceipt, error) {
	return DecisionReceipt{}, errNotImplemented
}

// CaseState returns a copy of one moderation case.
func (b *FileModerationBinding) CaseState(caseID string) (ModerationCase, bool) {
	return ModerationCase{}, false
}

// Visibility returns the content visibility derived from the latest revision.
func (b *FileModerationBinding) Visibility(submissionID string) (Visibility, error) {
	return Visibility{}, errNotImplemented
}

// Revisions returns the revision history of one submission in ascending order.
func (b *FileModerationBinding) Revisions(submissionID string) []Revision {
	return nil
}

// Cases returns the cases of one submission in revision order.
func (b *FileModerationBinding) Cases(submissionID string) []ModerationCase {
	return nil
}

// PendingCases counts cases that are still pending or in review.
func (b *FileModerationBinding) PendingCases() int {
	return 0
}

// Snapshot serialises the moderation service for recovery.
func (b *FileModerationBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the moderation content with a snapshot payload.
func (b *FileModerationBinding) Restore(data []byte) error {
	return errNotImplemented
}
