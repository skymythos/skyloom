package environmentconfig

import "context"

type Repository interface {
	ListEnvironments(context.Context) ([]Environment, error)
	GetEnvironment(context.Context, string) (Environment, error)
	SaveEnvironment(context.Context, Environment, uint64) (Environment, error)
	DeleteEnvironment(context.Context, string, uint64) error
	ListValues(context.Context, string, string, ArtifactKind, string) ([]SecretValue, error)
	LoadValues(context.Context, string, string, ArtifactRef, []string, []string) ([]SecretValue, []string, error)
	GetValue(context.Context, string, string, ArtifactKind, string, string) (SecretValue, error)
	SaveValue(context.Context, SecretValue, uint64) (SecretValue, error)
	GetTemplate(context.Context, ArtifactRef) (Template, error)
	SaveTemplate(context.Context, Template, uint64) (Template, error)
	GetRelease(context.Context, ArtifactRef, string) (Release, error)
	ListReleases(context.Context, ArtifactRef) ([]Release, error)
	SaveRelease(context.Context, Release) (Release, error)
	GetSnapshotByUseID(context.Context, string, string) (UseSnapshot, error)
	SaveSnapshot(context.Context, UseSnapshot) (UseSnapshot, error)
}

type Cipher interface {
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
	Version() string
}
