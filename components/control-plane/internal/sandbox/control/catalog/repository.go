package sandboxcatalog

import "context"

type Repository interface {
	GetDefinition(context.Context, string) (ProviderDefinition, error)
	ListDefinitions(context.Context) ([]ProviderDefinition, error)
	SaveDefinition(context.Context, ProviderDefinition, uint64) (ProviderDefinition, error)
	GetInstance(context.Context, string) (ProviderInstance, error)
	ListInstances(context.Context) ([]ProviderInstance, error)
	SaveInstance(context.Context, ProviderInstance, uint64) (ProviderInstance, error)
	GetTemplate(context.Context, TemplateRef) (TemplateRelease, error)
	PublishTemplate(context.Context, TemplateRelease) (TemplateRelease, error)
	GetPolicy(context.Context, string) (WorkspacePolicy, error)
	SavePolicy(context.Context, WorkspacePolicy, uint64) (WorkspacePolicy, error)
	UpsertReservation(context.Context, ResourceReservation) error
	CompareAndSwapReservation(context.Context, ResourceReservation, uint64) (bool, error)
	ListReservations(context.Context) ([]ResourceReservation, error)
	SetConnectionStatuses(context.Context, []string) error
}
