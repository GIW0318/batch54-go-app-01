package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// 清理计划对外返回的业务错误。
var (
	ErrNotImplemented   = errors.New("not implemented")
	ErrInvalidKey       = errors.New("invalid key")
	ErrInvalidValue     = errors.New("invalid value")
	ErrInvalidPlanID    = errors.New("invalid plan id")
	ErrEmptyManifest    = errors.New("empty manifest")
	ErrPlanExists       = errors.New("plan already exists")
	ErrPlanNotFound     = errors.New("plan not found")
	ErrKeyLimit         = errors.New("manifest key limit reached")
	ErrActivePlanLimit  = errors.New("active plan limit reached")
	ErrManifestFrozen   = errors.New("manifest frozen")
	ErrPlanNotFrozen    = errors.New("plan not frozen")
	ErrPlanAborted      = errors.New("plan aborted")
	ErrPlanCompleted    = errors.New("plan completed")
	ErrStateConflict    = errors.New("state conflict")
	ErrBatchOutOfRange  = errors.New("batch out of range")
	ErrManifestAborted  = errors.New("manifest of aborted plan")
	ErrPlanNotCompleted = errors.New("plan not completed")
	ErrBadSnapshot      = errors.New("bad snapshot")
)

// PlanState 是清理计划的推进状态。
type PlanState string

const (
	PlanDraft     PlanState = "draft"
	PlanFrozen    PlanState = "frozen"
	PlanPurging   PlanState = "purging"
	PlanCompleted PlanState = "completed"
	PlanAborted   PlanState = "aborted"
)

// KeyState 是单个缓存键在清理流程里的状态。
type KeyState string

const (
	KeyPending KeyState = "pending"
	KeyMarked  KeyState = "marked"
	KeyDeleted KeyState = "deleted"
)

// 读请求看到的三种结果。
const (
	ReadHit     = "hit"
	ReadMiss    = "miss"
	ReadPurging = "purging"
)

// PurgeConfig 保存清单与批次容量上限。
type PurgeConfig struct {
	MaxKeys        int
	BatchSize      int
	MaxActivePlans int
}

// PurgeSpec 是创建清理计划时的输入。
type PurgeSpec struct {
	PlanID string
	Tag    string
	Keys   []string
}

// PurgePlan 是清理计划的对外快照。
type PurgePlan struct {
	PlanID     string
	Tag        string
	State      PlanState
	Generation int
	KeyCount   int
}

// BatchOutcome 是一批标记或删除的结果。
type BatchOutcome struct {
	PlanID  string
	Batch   int
	Marked  int
	Deleted int
	Skipped int
}

// PurgeProgress 是清理计划的进度。
type PurgeProgress struct {
	PlanID    string
	State     PlanState
	Total     int
	Marked    int
	Deleted   int
	NextBatch int
	Batches   int
}

// ReadResult 是一次读请求的结果。
type ReadResult struct {
	Key     string
	Status  string
	Value   string
	Version int
}

// KeyStatus 是键的清理标记状态。
type KeyStatus struct {
	Key     string
	State   KeyState
	Version int
	PlanID  string
}

// 容量上限未显式配置时使用的兜底值；显式配置的正数始终作为硬上限。
const (
	defaultMaxKeys        = 10000
	defaultBatchSize      = 100
	defaultMaxActivePlans = 100
	snapshotSchemaVersion = 1
)

// keyEntry 是单个计划内某个清单键的清理记录。
type keyEntry struct {
	key           string
	state         KeyState
	frozenVersion int
}

// purgePlan 是 PurgePlan 背后的可变内部状态。
type purgePlan struct {
	id           string
	tag          string
	state        PlanState
	generation   int
	keys         []string
	entries      map[string]*keyEntry
	markedTotal  int
	deletedTotal int
}

func (p *purgePlan) view() PurgePlan {
	return PurgePlan{
		PlanID:     p.id,
		Tag:        p.tag,
		State:      p.state,
		Generation: p.generation,
		KeyCount:   len(p.keys),
	}
}

// CachePurgeManifest 维护缓存值、清理清单与批次进度。
type CachePurgeManifest struct {
	mu       sync.Mutex
	cfg      PurgeConfig
	values   map[string]string
	versions map[string]int
	plans    map[string]*purgePlan
}

// NewCachePurgeManifest 按给定配置创建清理计划管理器。
func NewCachePurgeManifest(cfg PurgeConfig) *CachePurgeManifest {
	return &CachePurgeManifest{
		cfg:      cfg,
		values:   make(map[string]string),
		versions: make(map[string]int),
		plans:    make(map[string]*purgePlan),
	}
}

// Config 返回配置。
func (m *CachePurgeManifest) Config() PurgeConfig {
	return m.cfg
}

func isBlankText(text string) bool {
	return strings.TrimSpace(text) == ""
}

// dedupePreserveOrder 按首次出现顺序去重。
func dedupePreserveOrder(keys []string) []string {
	seen := make(map[string]struct{}, len(keys))
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}

func (m *CachePurgeManifest) effectiveMaxKeys() int {
	if m.cfg.MaxKeys > 0 {
		return m.cfg.MaxKeys
	}
	return defaultMaxKeys
}

func (m *CachePurgeManifest) effectiveBatchSize() int {
	if m.cfg.BatchSize > 0 {
		return m.cfg.BatchSize
	}
	return defaultBatchSize
}

func (m *CachePurgeManifest) effectiveMaxActivePlans() int {
	if m.cfg.MaxActivePlans > 0 {
		return m.cfg.MaxActivePlans
	}
	return defaultMaxActivePlans
}

func isActiveState(state PlanState) bool {
	return state == PlanDraft || state == PlanFrozen || state == PlanPurging
}

func (m *CachePurgeManifest) activePlanCountLocked() int {
	count := 0
	for _, plan := range m.plans {
		if isActiveState(plan.state) {
			count++
		}
	}
	return count
}

// ActivePlans 返回尚未结束的计划数。
func (m *CachePurgeManifest) ActivePlans() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activePlanCountLocked()
}

// Write 写入一个缓存值并返回该键的新版本号。
func (m *CachePurgeManifest) Write(key, value string) (int, error) {
	if isBlankText(key) {
		return 0, ErrInvalidKey
	}
	if isBlankText(value) {
		return 0, ErrInvalidValue
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.versions[key]++
	m.values[key] = value
	return m.versions[key], nil
}

// keyViewLocked 在所有计划中解析键的清理状态；已标记优先，其次待清理，最后已删除。
func (m *CachePurgeManifest) keyViewLocked(key string) (KeyStatus, bool) {
	var pendingView *KeyStatus
	var deletedView *KeyStatus
	for _, plan := range m.plans {
		entry, ok := plan.entries[key]
		if !ok {
			continue
		}
		view := KeyStatus{
			Key:     key,
			State:   entry.state,
			Version: entry.frozenVersion,
			PlanID:  plan.id,
		}
		switch entry.state {
		case KeyMarked:
			return view, true
		case KeyPending:
			if pendingView == nil {
				copied := view
				pendingView = &copied
			}
		case KeyDeleted:
			if deletedView == nil {
				copied := view
				deletedView = &copied
			}
		}
	}
	if pendingView != nil {
		return *pendingView, true
	}
	if deletedView != nil {
		return *deletedView, true
	}
	return KeyStatus{}, false
}

// Read 按清理标记返回命中、未命中或清理中。
func (m *CachePurgeManifest) Read(key string) (ReadResult, error) {
	if isBlankText(key) {
		return ReadResult{}, ErrInvalidKey
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if status, ok := m.keyViewLocked(key); ok && status.State == KeyMarked {
		return ReadResult{Key: key, Status: ReadPurging}, nil
	}
	value, exists := m.values[key]
	if !exists {
		return ReadResult{Key: key, Status: ReadMiss}, nil
	}
	return ReadResult{
		Key:     key,
		Status:  ReadHit,
		Value:   value,
		Version: m.versions[key],
	}, nil
}

func newPurgePlan(planID, tag string, keys []string) *purgePlan {
	plan := &purgePlan{
		id:      planID,
		tag:     tag,
		state:   PlanDraft,
		keys:    keys,
		entries: make(map[string]*keyEntry, len(keys)),
	}
	for _, key := range keys {
		plan.entries[key] = &keyEntry{key: key, state: KeyPending}
	}
	return plan
}

// CreatePlan 创建一份清理计划草稿。
func (m *CachePurgeManifest) CreatePlan(spec PurgeSpec) (PurgePlan, error) {
	if isBlankText(spec.PlanID) {
		return PurgePlan{}, ErrInvalidPlanID
	}
	if len(spec.Keys) == 0 {
		return PurgePlan{}, ErrEmptyManifest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.plans[spec.PlanID]; exists {
		return PurgePlan{}, ErrPlanExists
	}
	keys := dedupePreserveOrder(spec.Keys)
	if len(keys) > m.effectiveMaxKeys() {
		return PurgePlan{}, ErrKeyLimit
	}
	if m.activePlanCountLocked() >= m.effectiveMaxActivePlans() {
		return PurgePlan{}, ErrActivePlanLimit
	}
	plan := newPurgePlan(spec.PlanID, spec.Tag, keys)
	m.plans[spec.PlanID] = plan
	return plan.view(), nil
}

// Freeze 冻结清单并记录此刻每个键的版本。
func (m *CachePurgeManifest) Freeze(planID string) (PurgePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return PurgePlan{}, ErrPlanNotFound
	}
	if plan.state != PlanDraft {
		return PurgePlan{}, ErrStateConflict
	}
	plan.state = PlanFrozen
	plan.generation++
	for _, key := range plan.keys {
		plan.entries[key].frozenVersion = m.versions[key]
	}
	return plan.view(), nil
}

// AppendKeys 尝试向草稿清单追加键。
func (m *CachePurgeManifest) AppendKeys(planID string, keys []string) (PurgePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return PurgePlan{}, ErrPlanNotFound
	}
	if plan.state != PlanDraft {
		return PurgePlan{}, ErrManifestFrozen
	}
	existing := make(map[string]struct{}, len(plan.keys)+len(keys))
	for _, key := range plan.keys {
		existing[key] = struct{}{}
	}
	var extra []string
	for _, key := range keys {
		if _, duplicate := existing[key]; duplicate {
			continue
		}
		existing[key] = struct{}{}
		extra = append(extra, key)
	}
	if len(plan.keys)+len(extra) > m.effectiveMaxKeys() {
		return PurgePlan{}, ErrKeyLimit
	}
	for _, key := range extra {
		plan.keys = append(plan.keys, key)
		plan.entries[key] = &keyEntry{key: key, state: KeyPending}
	}
	return plan.view(), nil
}

// Manifest 返回清单键的副本，调用方无法改动内部顺序。
func (m *CachePurgeManifest) Manifest(planID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return nil, ErrPlanNotFound
	}
	keys := make([]string, len(plan.keys))
	copy(keys, plan.keys)
	return keys, nil
}

func (m *CachePurgeManifest) batchCountLocked(plan *purgePlan) int {
	size := m.effectiveBatchSize()
	if len(plan.keys) == 0 {
		return 0
	}
	return (len(plan.keys) + size - 1) / size
}

// batchSpan 返回批次覆盖的清单下标区间 [start, end)。
func batchSpan(plan *purgePlan, batch, size int) (int, int, bool) {
	if batch < 0 || size <= 0 {
		return 0, 0, false
	}
	start := batch * size
	if start >= len(plan.keys) {
		return 0, 0, false
	}
	end := start + size
	if end > len(plan.keys) {
		end = len(plan.keys)
	}
	return start, end, true
}

func markBatchStateError(state PlanState) error {
	switch state {
	case PlanFrozen, PlanPurging:
		return nil
	case PlanDraft:
		return ErrPlanNotFrozen
	case PlanAborted:
		return ErrPlanAborted
	case PlanCompleted:
		return ErrPlanCompleted
	default:
		return ErrStateConflict
	}
}

// MarkBatch 标记一批键；只有待清理且版本与冻结时一致的键会被标记。
func (m *CachePurgeManifest) MarkBatch(planID string, batch int) (BatchOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return BatchOutcome{}, ErrPlanNotFound
	}
	if err := markBatchStateError(plan.state); err != nil {
		return BatchOutcome{}, err
	}
	size := m.effectiveBatchSize()
	start, end, ok := batchSpan(plan, batch, size)
	if !ok {
		return BatchOutcome{}, ErrBatchOutOfRange
	}

	plan.state = PlanPurging
	outcome := BatchOutcome{PlanID: planID, Batch: batch}
	for _, key := range plan.keys[start:end] {
		entry := plan.entries[key]
		if entry.state != KeyPending {
			outcome.Skipped++
			continue
		}
		if m.versions[key] != entry.frozenVersion {
			outcome.Skipped++
			continue
		}
		entry.state = KeyMarked
		plan.markedTotal++
		outcome.Marked++
	}
	return outcome, nil
}

// DeleteBatch 删除一批已标记且版本仍一致的键；重复执行不重复计数。
func (m *CachePurgeManifest) DeleteBatch(planID string, batch int) (BatchOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return BatchOutcome{}, ErrPlanNotFound
	}
	if plan.state == PlanAborted {
		return BatchOutcome{}, ErrPlanAborted
	}
	size := m.effectiveBatchSize()
	start, end, ok := batchSpan(plan, batch, size)
	if !ok {
		return BatchOutcome{}, ErrBatchOutOfRange
	}

	outcome := BatchOutcome{PlanID: planID, Batch: batch}
	for _, key := range plan.keys[start:end] {
		entry := plan.entries[key]
		if entry.state != KeyMarked {
			outcome.Skipped++
			continue
		}
		if m.versions[key] != entry.frozenVersion {
			outcome.Skipped++
			continue
		}
		delete(m.values, key)
		entry.state = KeyDeleted
		plan.deletedTotal++
		outcome.Deleted++
	}
	if plan.deletedTotal >= len(plan.keys) {
		plan.state = PlanCompleted
	}
	return outcome, nil
}

// Abort 把冻结或清理中的计划转为已中止，清单与标记保留。
func (m *CachePurgeManifest) Abort(planID string) (PurgePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return PurgePlan{}, ErrPlanNotFound
	}
	if plan.state != PlanFrozen && plan.state != PlanPurging {
		return PurgePlan{}, ErrStateConflict
	}
	plan.state = PlanAborted
	return plan.view(), nil
}

// nextBatchLocked 返回首个未完全删除的批次；全部删除时返回批次数。
func (m *CachePurgeManifest) nextBatchLocked(plan *purgePlan) int {
	size := m.effectiveBatchSize()
	batches := m.batchCountLocked(plan)
	for batch := 0; batch < batches; batch++ {
		start := batch * size
		end := start + size
		if end > len(plan.keys) {
			end = len(plan.keys)
		}
		for _, key := range plan.keys[start:end] {
			if plan.entries[key].state != KeyDeleted {
				return batch
			}
		}
	}
	return batches
}

func (m *CachePurgeManifest) progressLocked(plan *purgePlan) PurgeProgress {
	return PurgeProgress{
		PlanID:    plan.id,
		State:     plan.state,
		Total:     len(plan.keys),
		Marked:    plan.markedTotal,
		Deleted:   plan.deletedTotal,
		NextBatch: m.nextBatchLocked(plan),
		Batches:   m.batchCountLocked(plan),
	}
}

// Progress 返回当前进度。
func (m *CachePurgeManifest) Progress(planID string) (PurgeProgress, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return PurgeProgress{}, ErrPlanNotFound
	}
	return m.progressLocked(plan), nil
}

// Resume 把已冻结计划推进到清理中，不重置批次指针。
func (m *CachePurgeManifest) Resume(planID string) (PurgeProgress, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plan, ok := m.plans[planID]
	if !ok {
		return PurgeProgress{}, ErrPlanNotFound
	}
	switch plan.state {
	case PlanFrozen:
		plan.state = PlanPurging
	case PlanPurging:
		// 保持既有批次指针与累计进度。
	case PlanDraft:
		return PurgeProgress{}, ErrPlanNotFrozen
	case PlanAborted:
		return PurgeProgress{}, ErrPlanAborted
	case PlanCompleted:
		return PurgeProgress{}, ErrPlanCompleted
	default:
		return PurgeProgress{}, ErrStateConflict
	}
	return m.progressLocked(plan), nil
}

// KeyState 返回键在清理流程中的状态。
func (m *CachePurgeManifest) KeyState(key string) (KeyStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keyViewLocked(key)
}

// ReuseManifest 用已完成计划的清单创建一份新的草稿计划。
func (m *CachePurgeManifest) ReuseManifest(planID, newPlanID string) (PurgePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	source, ok := m.plans[planID]
	if !ok {
		return PurgePlan{}, ErrPlanNotFound
	}
	switch source.state {
	case PlanCompleted:
		// 只有已完成计划可以复用。
	case PlanAborted:
		return PurgePlan{}, ErrManifestAborted
	default:
		return PurgePlan{}, ErrPlanNotCompleted
	}
	if isBlankText(newPlanID) {
		return PurgePlan{}, ErrInvalidPlanID
	}
	if _, exists := m.plans[newPlanID]; exists {
		return PurgePlan{}, ErrPlanExists
	}
	keys := dedupePreserveOrder(source.keys)
	if len(keys) > m.effectiveMaxKeys() {
		return PurgePlan{}, ErrKeyLimit
	}
	if m.activePlanCountLocked() >= m.effectiveMaxActivePlans() {
		return PurgePlan{}, ErrActivePlanLimit
	}
	plan := newPurgePlan(newPlanID, source.tag, keys)
	m.plans[newPlanID] = plan
	return plan.view(), nil
}

// snapshotFile 是导出载荷的 JSON 结构。
type snapshotFile struct {
	Version  int               `json:"version"`
	Values   map[string]string `json:"values"`
	Versions map[string]int    `json:"versions"`
	Plans    []snapshotPlan    `json:"plans"`
}

type snapshotPlan struct {
	ID             string            `json:"id"`
	Tag            string            `json:"tag"`
	State          string            `json:"state"`
	Generation     int               `json:"generation"`
	Keys           []string          `json:"keys"`
	MarkedTotal    int               `json:"marked_total"`
	DeletedTotal   int               `json:"deleted_total"`
	KeyStates      map[string]string `json:"key_states"`
	FrozenVersions map[string]int    `json:"frozen_versions"`
}

// Snapshot 导出计划状态、代际、清单、批次进度、键标记与值版本。
func (m *CachePurgeManifest) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := snapshotFile{
		Version:  snapshotSchemaVersion,
		Values:   make(map[string]string, len(m.values)),
		Versions: make(map[string]int, len(m.versions)),
		Plans:    make([]snapshotPlan, 0, len(m.plans)),
	}
	for key, value := range m.values {
		snapshot.Values[key] = value
	}
	for key, version := range m.versions {
		snapshot.Versions[key] = version
	}

	planIDs := make([]string, 0, len(m.plans))
	for planID := range m.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)

	for _, planID := range planIDs {
		plan := m.plans[planID]
		record := snapshotPlan{
			ID:             plan.id,
			Tag:            plan.tag,
			State:          string(plan.state),
			Generation:     plan.generation,
			Keys:           append([]string(nil), plan.keys...),
			MarkedTotal:    plan.markedTotal,
			DeletedTotal:   plan.deletedTotal,
			KeyStates:      make(map[string]string, len(plan.keys)),
			FrozenVersions: make(map[string]int, len(plan.keys)),
		}
		for _, key := range plan.keys {
			entry := plan.entries[key]
			record.KeyStates[key] = string(entry.state)
			record.FrozenVersions[key] = entry.frozenVersion
		}
		snapshot.Plans = append(snapshot.Plans, record)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// buildPlanFromSnapshot 校验并重建单个计划；任何不一致都视为损坏载荷。
func buildPlanFromSnapshot(record snapshotPlan) (*purgePlan, error) {
	if isBlankText(record.ID) || len(record.Keys) == 0 {
		return nil, ErrBadSnapshot
	}
	switch PlanState(record.State) {
	case PlanDraft, PlanFrozen, PlanPurging, PlanCompleted, PlanAborted:
	default:
		return nil, ErrBadSnapshot
	}
	if record.Generation < 0 || record.MarkedTotal < 0 || record.DeletedTotal < 0 {
		return nil, ErrBadSnapshot
	}
	if len(dedupePreserveOrder(record.Keys)) != len(record.Keys) {
		return nil, ErrBadSnapshot
	}

	plan := &purgePlan{
		id:           record.ID,
		tag:          record.Tag,
		state:        PlanState(record.State),
		generation:   record.Generation,
		keys:         append([]string(nil), record.Keys...),
		entries:      make(map[string]*keyEntry, len(record.Keys)),
		markedTotal:  record.MarkedTotal,
		deletedTotal: record.DeletedTotal,
	}

	markedSeen := 0
	deletedSeen := 0
	for _, key := range plan.keys {
		state := KeyPending
		if raw, ok := record.KeyStates[key]; ok {
			switch KeyState(raw) {
			case KeyPending, KeyMarked, KeyDeleted:
				state = KeyState(raw)
			default:
				return nil, ErrBadSnapshot
			}
		}
		frozenVersion := 0
		if version, ok := record.FrozenVersions[key]; ok {
			if version < 0 {
				return nil, ErrBadSnapshot
			}
			frozenVersion = version
		}
		plan.entries[key] = &keyEntry{key: key, state: state, frozenVersion: frozenVersion}
		switch state {
		case KeyMarked:
			markedSeen++
		case KeyDeleted:
			markedSeen++
			deletedSeen++
		}
	}
	if plan.markedTotal != markedSeen || plan.deletedTotal != deletedSeen {
		return nil, ErrBadSnapshot
	}
	return plan, nil
}

// Restore 从导出内容整体恢复；载荷损坏时返回 ErrBadSnapshot 且现有计划保持不变。
func (m *CachePurgeManifest) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != snapshotSchemaVersion {
		return ErrBadSnapshot
	}

	values := make(map[string]string, len(snapshot.Values))
	for key, value := range snapshot.Values {
		values[key] = value
	}
	versions := make(map[string]int, len(snapshot.Versions))
	for key, version := range snapshot.Versions {
		versions[key] = version
	}
	plans := make(map[string]*purgePlan, len(snapshot.Plans))
	for _, record := range snapshot.Plans {
		plan, err := buildPlanFromSnapshot(record)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := plans[plan.id]; exists {
			return ErrBadSnapshot
		}
		plans[plan.id] = plan
	}

	m.values = values
	m.versions = versions
	m.plans = plans
	return nil
}
