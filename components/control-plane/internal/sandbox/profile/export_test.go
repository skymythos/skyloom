package environmentconfig

import (
	"context"
	"encoding/json"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// EnvironmentFlowsSQL 让外部测试直接执行流程使用方查询，检查它返回的行和字段。
var EnvironmentFlowsSQL = environmentFlows

const VariableKind = variableKind

func AAD(e, u string, k ArtifactKind, a, key string) []byte {
	return aad(e, u, k, a, key)
}

func PersonalEnvironmentID(subjectID string) string {
	return personalEnvironmentID(subjectID)
}

func SetRepository(s *Service, r Repository) {
	s.repository = r
}

func SetCipher(s *Service, c Cipher) {
	s.cipher = c
}

func AuthorizeRuntimeSelection(ctx context.Context, s *Service, p iam.Principal, workspaceID string, selection *artifactruntime.Selection) error {
	return s.authorizeRuntimeSelection(ctx, p, workspaceID, selection)
}

func MigrateCapabilities(caps []Capability) ([]Capability, bool) {
	return migrateCapabilities(caps)
}

func CurrentMCPSource(ctx context.Context, s *Service, p iam.Principal, workspaceID, environmentID, artifactID, version, releaseVersion string) (json.RawMessage, map[string]uint64, error) {
	return s.currentMCPSource(ctx, p, workspaceID, environmentID, artifactID, version, releaseVersion)
}

var (
	LegacyPlatformAAD = legacyPlatformAAD
	PlaceholdersMatch = placeholdersMatch
	Render            = render
)

func SetUsage(s *Service, u EnvironmentUsage) {
	s.usage = u
}

func VariableRows(ctx context.Context, s *Service, environmentID string) ([]SecretValue, error) {
	return s.variableRows(ctx, environmentID)
}

func UnwrapValue(ctx context.Context, s *Service, v SecretValue) ([]byte, error) {
	return s.unwrapValue(ctx, v)
}

func SeedLegacyVariableReference(ctx context.Context, s *Service, p iam.Principal, environmentID, key, target string, secret bool) error {
	env, err := s.GetEnvironment(ctx, p, environmentID)
	if err != nil {
		return err
	}
	request := SaveVariableRequest{
		EnvironmentID: environmentID,
		Key:           key,
		Binding:       binding.Value{Kind: "envRef", Key: target},
		Secret:        secret,
	}
	row, err := s.encryptVariable(ctx, p, env, request, storedVariable{Binding: request.Binding, Secret: secret})
	if err != nil {
		return err
	}
	return s.repository.(variableRepository).MutateVariables(ctx, environmentID, func([]SecretValue) (VariableMutation, error) {
		return VariableMutation{Put: &row}, nil
	})
}
