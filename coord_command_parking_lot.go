package task

import "errors"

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

// CoordCommandParkingLot 维护实体的暂存命令分组与版本比对。
type CoordCommandParkingLot struct {
	cfg      ParkingConfig
	entities map[string]*EntityVersion
	commands map[string]*ParkedCommand
	order    []string
	nextSeq  int
	status   ParkingStatus
}

// NewCoordCommandParkingLot 按给定配置创建暂存区。
func NewCoordCommandParkingLot(cfg ParkingConfig) *CoordCommandParkingLot {
	return &CoordCommandParkingLot{cfg: cfg}
}

// Config 返回暂存区配置。
func (l *CoordCommandParkingLot) Config() ParkingConfig {
	return ParkingConfig{}
}

// LockEntity 为实体登记一条持有原因并钉住当前版本。
func (l *CoordCommandParkingLot) LockEntity(entityID, reason string, version int) (EntityVersion, error) {
	return EntityVersion{}, ErrNotImplemented
}

// RestoreEntity 按原因解除持有。
func (l *CoordCommandParkingLot) RestoreEntity(entityID, reason string) (EntityVersion, error) {
	return EntityVersion{}, ErrNotImplemented
}

// Submit 接收一条业务命令，必要时进入暂存。
func (l *CoordCommandParkingLot) Submit(entityID, commandID, kind, payload string, expectedVersion int) (ParkedCommand, error) {
	return ParkedCommand{}, ErrNotImplemented
}

// ReleaseNext 按接收顺序放行该实体最前面的一条未取消命令。
func (l *CoordCommandParkingLot) ReleaseNext(entityID string) (ParkedCommand, error) {
	return ParkedCommand{}, ErrNotImplemented
}

// Cancel 取消一条尚未执行的命令。
func (l *CoordCommandParkingLot) Cancel(entityID, commandID string) (ParkedCommand, error) {
	return ParkedCommand{}, ErrNotImplemented
}

// CommandState 按标识查询命令。
func (l *CoordCommandParkingLot) CommandState(entityID, commandID string) (ParkedCommand, bool) {
	return ParkedCommand{}, false
}

// Pending 按接收顺序返回该实体尚未结束的命令。
func (l *CoordCommandParkingLot) Pending(entityID string) []ParkedCommand {
	return nil
}

// EntityState 返回实体版本与持有状态。
func (l *CoordCommandParkingLot) EntityState(entityID string) (EntityVersion, bool) {
	return EntityVersion{}, false
}

// ParkingState 返回暂存区整体状态。
func (l *CoordCommandParkingLot) ParkingState() ParkingStatus {
	return ""
}

// CloseParking 关闭暂存区，不再接收新命令。
func (l *CoordCommandParkingLot) CloseParking() error {
	return ErrNotImplemented
}

// Snapshot 导出暂存区。
func (l *CoordCommandParkingLot) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore 从导出内容恢复暂存区。
func (l *CoordCommandParkingLot) Restore(data []byte) error {
	return ErrNotImplemented
}
