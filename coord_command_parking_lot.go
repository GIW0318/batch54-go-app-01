package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	holdReasonLock    = "lock"
	holdReasonMigrate = "migrate"

	snapshotFormat   = "gsb/batch54-go-app-coord-08/coord-command-parking-lot"
	snapshotRevision = 1
)

// 暂存区对外返回的业务错误。
var (
	ErrNotImplemented   = errors.New("not implemented")
	ErrInvalidEntityID  = errors.New("invalid entity id")
	ErrInvalidCommandID = errors.New("invalid command id")
	ErrInvalidKind      = errors.New("invalid command kind")
	ErrInvalidVersion   = errors.New("invalid expected version")
	ErrInvalidHold      = errors.New("invalid hold reason")
	ErrEntityNotFound   = errors.New("entity not found")
	ErrEntityHeld       = errors.New("entity still held")
	ErrEntityNotHeld    = errors.New("entity hold not present")
	ErrCommandExists    = errors.New("command already known")
	ErrCommandNotFound  = errors.New("command not found")
	ErrParkingLimit     = errors.New("parking limit reached")
	ErrGroupBlocked     = errors.New("parking group blocked")
	ErrVersionConflict  = errors.New("expected version conflict")
	ErrNotCancellable   = errors.New("command not cancellable")
	ErrParkingClosed    = errors.New("parking closed")
	ErrNoPending        = errors.New("no pending command")
	ErrBadSnapshot      = errors.New("bad snapshot")
)

// CommandStatus 是单条业务命令在暂存区里的状态。
type CommandStatus string

const (
	CommandReceived  CommandStatus = "received"
	CommandParked    CommandStatus = "parked"
	CommandReady     CommandStatus = "ready"
	CommandExecuted  CommandStatus = "executed"
	CommandConflict  CommandStatus = "conflict"
	CommandCancelled CommandStatus = "cancelled"
)

// EntityStatus 是实体当前是否还能直接接受业务写入。
type EntityStatus string

const (
	EntityWritable  EntityStatus = "writable"
	EntityLocked    EntityStatus = "locked"
	EntityMigrating EntityStatus = "migrating"
)

// ParkingStatus 是暂存区整体的开关状态。
type ParkingStatus string

const (
	ParkingOpen   ParkingStatus = "open"
	ParkingClosed ParkingStatus = "closed"
)

// ParkingConfig 保存暂存区容量上限。
type ParkingConfig struct {
	MaxParkedPerEntity int
	MaxParkedTotal     int
}

// EntityVersion 是实体版本与当前持有原因。
type EntityVersion struct {
	EntityID string
	Version  int
	Status   EntityStatus
	Holds    []string
}

// ParkedCommand 是进入暂存区的一条业务命令。
type ParkedCommand struct {
	CommandID       string
	EntityID        string
	Kind            string
	Payload         string
	ExpectedVersion int
	Status          CommandStatus
	Sequence        int
	ConflictReason  string
}

type parkingSnapshot struct {
	Format        string                    `json:"format"`
	Revision      int                       `json:"revision"`
	ParkingStatus ParkingStatus             `json:"parking_status"`
	NextSequence  int                       `json:"next_sequence"`
	Entities      map[string]*EntityVersion `json:"entities"`
	Commands      map[string]*ParkedCommand `json:"commands"`
	Order         []string                  `json:"order"`
}

// CoordCommandParkingLot 维护实体的暂存命令分组与版本比对。
type CoordCommandParkingLot struct {
	mu       sync.Mutex
	cfg      ParkingConfig
	entities map[string]*EntityVersion
	commands map[string]*ParkedCommand
	order    []string
	nextSeq  int
	status   ParkingStatus
}

// NewCoordCommandParkingLot 按给定配置创建暂存区。
func NewCoordCommandParkingLot(cfg ParkingConfig) *CoordCommandParkingLot {
	return &CoordCommandParkingLot{
		cfg:      cfg,
		entities: make(map[string]*EntityVersion),
		commands: make(map[string]*ParkedCommand),
		order:    make([]string, 0),
		status:   ParkingOpen,
	}
}

// Config 返回暂存区配置。
func (l *CoordCommandParkingLot) Config() ParkingConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func validHoldReason(reason string) bool {
	return reason == holdReasonLock || reason == holdReasonMigrate
}

func validEntityStatus(status EntityStatus) bool {
	return status == EntityWritable || status == EntityLocked || status == EntityMigrating
}

func validCommandStatus(status CommandStatus) bool {
	switch status {
	case CommandReceived, CommandParked, CommandReady, CommandExecuted, CommandConflict, CommandCancelled:
		return true
	default:
		return false
	}
}

func statusForHoldReason(reason string) EntityStatus {
	if reason == holdReasonMigrate {
		return EntityMigrating
	}
	return EntityLocked
}

func statusForHolds(holds []string) EntityStatus {
	if len(holds) == 0 {
		return EntityWritable
	}
	return statusForHoldReason(holds[len(holds)-1])
}

func cloneEntityState(entity *EntityVersion) EntityVersion {
	if entity == nil {
		return EntityVersion{}
	}
	copied := *entity
	copied.Holds = append([]string(nil), entity.Holds...)
	if copied.Holds == nil {
		copied.Holds = []string{}
	}
	return copied
}

// commandStillOpen reports whether a command has not reached a terminal state.
// A conflict remains the ordered head of its group until an external intervention.
func commandStillOpen(status CommandStatus) bool {
	return status != CommandExecuted && status != CommandCancelled
}

// LockEntity 为实体登记一条持有原因并钉住当前版本。
func (l *CoordCommandParkingLot) LockEntity(entityID, reason string, version int) (EntityVersion, error) {
	if strings.TrimSpace(entityID) == "" {
		return EntityVersion{}, ErrInvalidEntityID
	}
	if !validHoldReason(reason) {
		return EntityVersion{}, ErrInvalidHold
	}
	if version < 1 {
		return EntityVersion{}, ErrInvalidVersion
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	entity, exists := l.entities[entityID]
	if !exists {
		entity = &EntityVersion{
			EntityID: entityID,
			Version:  version,
			Status:   statusForHoldReason(reason),
			Holds:    []string{reason},
		}
		l.entities[entityID] = entity
		return cloneEntityState(entity), nil
	}

	for _, heldReason := range entity.Holds {
		if heldReason == reason {
			return EntityVersion{}, ErrEntityHeld
		}
	}

	entity.Holds = append(entity.Holds, reason)
	entity.Status = statusForHoldReason(reason)
	return cloneEntityState(entity), nil
}

// RestoreEntity 按原因解除持有。
func (l *CoordCommandParkingLot) RestoreEntity(entityID, reason string) (EntityVersion, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entity, exists := l.entities[entityID]
	if !exists {
		return EntityVersion{}, ErrEntityNotHeld
	}

	holdIndex := -1
	for index, heldReason := range entity.Holds {
		if heldReason == reason {
			holdIndex = index
			break
		}
	}
	if holdIndex == -1 {
		return EntityVersion{}, ErrEntityNotHeld
	}

	entity.Holds = append(entity.Holds[:holdIndex], entity.Holds[holdIndex+1:]...)
	if len(entity.Holds) == 0 {
		entity.Holds = []string{}
		entity.Status = EntityWritable
	} else {
		entity.Status = statusForHoldReason(entity.Holds[len(entity.Holds)-1])
	}

	return cloneEntityState(entity), nil
}

func (l *CoordCommandParkingLot) countOpenCommandsLocked(entityID string) (perEntity int, total int) {
	for _, command := range l.commands {
		if !commandStillOpen(command.Status) {
			continue
		}
		total++
		if command.EntityID == entityID {
			perEntity++
		}
	}
	return perEntity, total
}

// Submit 接收一条业务命令，必要时进入暂存。
func (l *CoordCommandParkingLot) Submit(entityID, commandID, kind, payload string, expectedVersion int) (ParkedCommand, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.status == ParkingClosed {
		return ParkedCommand{}, ErrParkingClosed
	}

	entity, exists := l.entities[entityID]
	if !exists {
		return ParkedCommand{}, ErrEntityNotFound
	}
	if strings.TrimSpace(commandID) == "" {
		return ParkedCommand{}, ErrInvalidCommandID
	}
	if strings.TrimSpace(kind) == "" {
		return ParkedCommand{}, ErrInvalidKind
	}
	if expectedVersion < 1 {
		return ParkedCommand{}, ErrInvalidVersion
	}
	if _, exists := l.commands[commandID]; exists {
		return ParkedCommand{}, ErrCommandExists
	}

	perEntity, total := l.countOpenCommandsLocked(entityID)
	if l.cfg.MaxParkedPerEntity > 0 && perEntity >= l.cfg.MaxParkedPerEntity {
		return ParkedCommand{}, ErrParkingLimit
	}
	if l.cfg.MaxParkedTotal > 0 && total >= l.cfg.MaxParkedTotal {
		return ParkedCommand{}, ErrParkingLimit
	}

	l.nextSeq++
	status := CommandReady
	if len(entity.Holds) > 0 {
		status = CommandParked
	}

	command := &ParkedCommand{
		CommandID:       commandID,
		EntityID:        entityID,
		Kind:            kind,
		Payload:         payload,
		ExpectedVersion: expectedVersion,
		Status:          status,
		Sequence:        l.nextSeq,
	}
	l.commands[commandID] = command
	l.order = append(l.order, commandID)
	return *command, nil
}

// headCommandLocked returns the earliest still-open command for an entity.
// Executed and cancelled commands are skipped; a conflict is the blocking head.
func (l *CoordCommandParkingLot) headCommandLocked(entityID string) *ParkedCommand {
	var head *ParkedCommand
	for _, command := range l.commands {
		if command.EntityID != entityID || !commandStillOpen(command.Status) {
			continue
		}
		if head == nil || command.Sequence < head.Sequence {
			head = command
		}
	}
	return head
}

// ReleaseNext 按接收顺序放行该实体最前面的一条未取消命令。
func (l *CoordCommandParkingLot) ReleaseNext(entityID string) (ParkedCommand, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entity, exists := l.entities[entityID]
	if !exists {
		return ParkedCommand{}, ErrEntityNotFound
	}
	if len(entity.Holds) > 0 {
		return ParkedCommand{}, ErrEntityHeld
	}

	head := l.headCommandLocked(entityID)
	if head == nil {
		return ParkedCommand{}, ErrNoPending
	}
	if head.Status == CommandConflict {
		return *head, ErrGroupBlocked
	}
	if head.Status != CommandParked && head.Status != CommandReady && head.Status != CommandReceived {
		return *head, ErrGroupBlocked
	}

	if head.ExpectedVersion != entity.Version {
		head.Status = CommandConflict
		head.ConflictReason = fmt.Sprintf(
			"expected version %d but entity %s is at version %d",
			head.ExpectedVersion, entityID, entity.Version,
		)
		return *head, ErrVersionConflict
	}

	head.Status = CommandExecuted
	head.ConflictReason = ""
	entity.Version++
	return *head, nil
}

// Cancel 取消一条尚未执行的命令。
func (l *CoordCommandParkingLot) Cancel(entityID, commandID string) (ParkedCommand, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	command, exists := l.commands[commandID]
	if !exists || command.EntityID != entityID {
		return ParkedCommand{}, ErrCommandNotFound
	}

	switch command.Status {
	case CommandParked, CommandReady, CommandReceived:
		command.Status = CommandCancelled
		return *command, nil
	case CommandConflict, CommandExecuted, CommandCancelled:
		return *command, ErrNotCancellable
	default:
		return *command, ErrNotCancellable
	}
}

// CommandState 按标识查询命令。
func (l *CoordCommandParkingLot) CommandState(entityID, commandID string) (ParkedCommand, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	command, exists := l.commands[commandID]
	if !exists || command.EntityID != entityID {
		return ParkedCommand{}, false
	}
	return *command, true
}

// Pending 按接收顺序返回该实体尚未结束的命令。
func (l *CoordCommandParkingLot) Pending(entityID string) []ParkedCommand {
	l.mu.Lock()
	defer l.mu.Unlock()

	var pending []ParkedCommand
	for _, commandID := range l.order {
		command := l.commands[commandID]
		if command == nil || command.EntityID != entityID {
			continue
		}
		if !commandStillOpen(command.Status) {
			continue
		}
		pending = append(pending, *command)
	}
	return pending
}

// EntityState 返回实体版本与持有状态。
func (l *CoordCommandParkingLot) EntityState(entityID string) (EntityVersion, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entity, exists := l.entities[entityID]
	if !exists {
		return EntityVersion{}, false
	}
	return cloneEntityState(entity), true
}

// ParkingState 返回暂存区整体的开关状态。
func (l *CoordCommandParkingLot) ParkingState() ParkingStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status
}

// CloseParking 关闭暂存区，不再接收新命令。
func (l *CoordCommandParkingLot) CloseParking() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.status = ParkingClosed
	return nil
}

// Snapshot 导出暂存区。
func (l *CoordCommandParkingLot) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	payload := parkingSnapshot{
		Format:        snapshotFormat,
		Revision:      snapshotRevision,
		ParkingStatus: l.status,
		NextSequence:  l.nextSeq,
		Entities:      l.entities,
		Commands:      l.commands,
		Order:         append([]string(nil), l.order...),
	}
	return json.Marshal(payload)
}

func validateSnapshot(payload parkingSnapshot) error {
	if payload.Format != snapshotFormat || payload.Revision != snapshotRevision {
		return errors.New("unsupported snapshot format")
	}
	if payload.ParkingStatus != ParkingOpen && payload.ParkingStatus != ParkingClosed {
		return errors.New("invalid parking status")
	}
	if payload.NextSequence < 0 {
		return errors.New("invalid next sequence")
	}
	if len(payload.Order) != len(payload.Commands) {
		return errors.New("order and command count mismatch")
	}
	if len(payload.Commands) != payload.NextSequence {
		return errors.New("sequence counter and command count mismatch")
	}

	entities := make(map[string]*EntityVersion, len(payload.Entities))
	for entityID, entity := range payload.Entities {
		if entity == nil || strings.TrimSpace(entityID) == "" || entity.EntityID != entityID {
			return errors.New("invalid entity identity")
		}
		if entity.Version < 1 || !validEntityStatus(entity.Status) {
			return errors.New("invalid entity version or status")
		}

		holds := make([]string, 0, len(entity.Holds))
		seenHolds := make(map[string]struct{}, len(entity.Holds))
		for _, reason := range entity.Holds {
			if !validHoldReason(reason) {
				return errors.New("invalid hold reason in snapshot")
			}
			if _, exists := seenHolds[reason]; exists {
				return errors.New("duplicate hold reason in snapshot")
			}
			seenHolds[reason] = struct{}{}
			holds = append(holds, reason)
		}
		if entity.Status != statusForHolds(holds) {
			return errors.New("entity status does not match holds")
		}
		entity.Holds = holds
		entities[entityID] = entity
	}

	commands := make(map[string]*ParkedCommand, len(payload.Commands))
	seenSequences := make(map[int]struct{}, len(payload.Commands))
	for commandID, command := range payload.Commands {
		if command == nil || strings.TrimSpace(commandID) == "" || command.CommandID != commandID {
			return errors.New("invalid command identity")
		}
		if strings.TrimSpace(command.EntityID) == "" {
			return errors.New("invalid command entity")
		}
		if _, exists := entities[command.EntityID]; !exists {
			return errors.New("command references unknown entity")
		}
		if command.ExpectedVersion < 1 {
			return errors.New("invalid expected version")
		}
		if command.Sequence < 1 || command.Sequence > payload.NextSequence {
			return errors.New("command sequence out of range")
		}
		if _, exists := seenSequences[command.Sequence]; exists {
			return errors.New("duplicate command sequence")
		}
		if !validCommandStatus(command.Status) {
			return errors.New("invalid command status")
		}
		if command.Status == CommandConflict && strings.TrimSpace(command.ConflictReason) == "" {
			return errors.New("conflict command lacks reason")
		}
		seenSequences[command.Sequence] = struct{}{}
		commands[commandID] = command
	}

	seenOrder := make(map[string]struct{}, len(payload.Order))
	for position, commandID := range payload.Order {
		command, exists := commands[commandID]
		if !exists {
			return errors.New("order references unknown command")
		}
		if _, duplicated := seenOrder[commandID]; duplicated {
			return errors.New("duplicate command in order")
		}
		seenOrder[commandID] = struct{}{}
		if command.Sequence != position+1 {
			return errors.New("order does not match receive sequence")
		}
	}

	return nil
}

// Restore 从导出内容恢复暂存区。
func (l *CoordCommandParkingLot) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var payload parkingSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	l.entities = payload.Entities
	l.commands = payload.Commands
	l.order = append([]string(nil), payload.Order...)
	l.nextSeq = payload.NextSequence
	l.status = payload.ParkingStatus
	return nil
}
