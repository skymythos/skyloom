package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrPersonalEnvironmentNotFound         = errors.New("personal development environment not found")
	ErrPersonalEnvironmentExists           = errors.New("personal development environment already exists")
	ErrPersonalEnvironmentRevisionConflict = errors.New("personal development environment revision conflict")
	ErrPersonalEnvironmentInvalid          = errors.New("invalid personal development environment")
)

// PersonalEnvironment is the durable, user-owned control-plane record for a
// development environment. Its PVC identity is immutable after creation; a
// deleted record remains authoritative until the physical volume is purged.
type PersonalEnvironment struct {
	ID                   string
	UserID               string
	Handle               string
	Name                 string
	Size                 string
	Tier                 string
	Image                string
	ImageTemplateID      string
	OperatingSystem      string
	CPUMillis            int
	MemoryMiB            int
	CPULimitMillis       int
	MemoryLimitMiB       int
	RuntimeRevision      string
	TemplateRef          string
	ManagedServicesJSON  json.RawMessage
	AgentCLIPlanJSON     json.RawMessage
	AgentCLIStatusesJSON json.RawMessage
	// ArtifactConfigurationJSON contains the value-free selection only. Rendered
	// configuration is supplied exclusively through a one-time SecretLease.
	ArtifactConfigurationJSON json.RawMessage
	// RuntimeUpgradeJSON is a value-free recovery journal. It contains image
	// references and fences, never rendered configuration or credentials.
	RuntimeUpgradeJSON json.RawMessage
	// ResourceUpgradeJSON freezes the CPU/MEM target until the stopped runtime and record converge.
	ResourceUpgradeJSON json.RawMessage
	// ResourceUpgradeReceiptJSON recognizes retries after an acknowledged-or-unknown final commit.
	ResourceUpgradeReceiptJSON json.RawMessage
	WorkspaceReference         string
	WorkspaceIdentity          string
	WorkspaceSizeGiB           int
	StorageProfile             string
	DesiredState               string
	ObservedState              string
	IdleTimeoutSeconds         *int64 // nil means the owner selected "never stop".
	LastActivityAt             time.Time
	DeletedAt                  *time.Time
	PurgeAfter                 *time.Time
	Revision                   uint64
	BackupStatus               string
	LegacyMigrationStatus      string
	CreatedAt                  time.Time
	UpdatedAt                  time.Time
}

// PersonalEnvironmentRepository persists the one-per-user personal
// development environment aggregate. Get always returns a soft-deleted record
// so callers cannot accidentally allocate a replacement PVC during recovery.
type PersonalEnvironmentRepository interface {
	// WithLifecycleLock 用于只读账本快照；副作用必须使用带版本的 WithLifecycleOperation。
	WithLifecycleLock(context.Context, string, func() error) error
	WithLifecycleOperation(context.Context, string, func(context.Context) error) error
	CreatePersonalEnvironment(context.Context, PersonalEnvironment) (PersonalEnvironment, error)
	GetPersonalEnvironment(context.Context, string) (PersonalEnvironment, error)
	ListPersonalEnvironments(context.Context) ([]PersonalEnvironment, error)
	SavePersonalEnvironment(context.Context, PersonalEnvironment, uint64) (PersonalEnvironment, error)
	SavePersonalEnvironmentRuntimeUpgrade(context.Context, PersonalEnvironment, uint64) (PersonalEnvironment, error)
	SavePersonalEnvironmentResourceUpgrade(context.Context, PersonalEnvironment, uint64) (PersonalEnvironment, error)
	PurgePersonalEnvironment(context.Context, string, string, uint64) error
}

func (value PersonalEnvironment) validateForCreate() error {
	if value.ID == "" || value.UserID == "" || value.Handle == "" || value.Name == "" || value.Size == "" || value.Image == "" || value.ImageTemplateID == "" || value.OperatingSystem == "" || value.CPUMillis < 1 || value.MemoryMiB < 1 || value.RuntimeRevision == "" || value.TemplateRef == "" || !json.Valid(value.ManagedServicesJSON) || !json.Valid(value.AgentCLIPlanJSON) || !json.Valid(value.AgentCLIStatusesJSON) || value.ArtifactConfigurationJSON != nil && !json.Valid(value.ArtifactConfigurationJSON) || value.WorkspaceReference == "" || value.WorkspaceIdentity == "" || value.WorkspaceSizeGiB < 1 || value.DesiredState == "" || value.ObservedState == "" || value.LastActivityAt.IsZero() || value.BackupStatus == "" || value.LegacyMigrationStatus == "" || value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() {
		return ErrPersonalEnvironmentInvalid
	}
	if value.Tier != "" && value.Tier != TierCompanion && value.Tier != TierWorkstation {
		return ErrPersonalEnvironmentInvalid
	}
	if value.CPULimitMillis < 0 || (value.CPULimitMillis > 0 && value.CPULimitMillis < value.CPUMillis) {
		return ErrPersonalEnvironmentInvalid
	}
	if value.MemoryLimitMiB < 0 || (value.MemoryLimitMiB > 0 && value.MemoryLimitMiB < value.MemoryMiB) {
		return ErrPersonalEnvironmentInvalid
	}
	if value.IdleTimeoutSeconds != nil && *value.IdleTimeoutSeconds < 1 {
		return ErrPersonalEnvironmentInvalid
	}
	if (value.DeletedAt == nil) != (value.PurgeAfter == nil) {
		return ErrPersonalEnvironmentInvalid
	}
	if value.DeletedAt != nil && !value.PurgeAfter.After(*value.DeletedAt) {
		return ErrPersonalEnvironmentInvalid
	}
	return nil
}

func (value PersonalEnvironment) validateForSave() error {
	if err := value.validateForCreate(); err != nil {
		return err
	}
	if value.Revision == 0 {
		return ErrPersonalEnvironmentInvalid
	}
	return nil
}
