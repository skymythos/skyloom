package toolchain

import "context"

type Repository interface {
	GetRelease(context.Context, string) (Release, error)
	ListReleases(context.Context) ([]Release, error)
	PublishRelease(context.Context, Release) (Release, error)
	GetSourceProfile(context.Context, string) (SourceProfile, error)
	ListSourceProfiles(context.Context) ([]SourceProfile, error)
	SaveSourceProfile(context.Context, SourceProfile, uint64) (SourceProfile, error)
	GetPolicy(context.Context, string) (WorkspacePolicy, error)
	SavePolicy(context.Context, WorkspacePolicy, uint64) (WorkspacePolicy, error)
}
