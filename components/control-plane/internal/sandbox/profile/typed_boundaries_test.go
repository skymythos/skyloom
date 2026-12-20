package environmentconfig_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

type variableReadFailure struct {
	ec.Repository
	kind ec.ArtifactKind
	err  error
}

func (r variableReadFailure) ListValues(ctx context.Context, e, u string, kind ec.ArtifactKind, a string) ([]ec.SecretValue, error) {
	if kind == r.kind {
		return nil, r.err
	}
	return r.Repository.ListValues(ctx, e, u, kind, a)
}

type snapshotReadFailure struct {
	ec.Repository
	err error
}

func (r snapshotReadFailure) GetSnapshotByUseID(context.Context, string, string) (ec.UseSnapshot, error) {
	return ec.UseSnapshot{}, r.err
}

type variableCipherFailure struct {
	ec.Cipher
	err error
}

func (c variableCipherFailure) Wrap(context.Context, []byte, []byte) (string, error) {
	return "", c.err
}

func typedPersonalRequest(t *testing.T, s *ec.Service) ec.ResolveRequest {
	t.Helper()
	_, err := s.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", Content: json.RawMessage(`{"mcpServers":{"tools":{"url":"https://example.test","parameterBindings":{"query":{"key":{"kind":"envRef","key":"TOOLS_KEY"}}}}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	return ec.ResolveRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", TemplateVersion: "current", UseID: "personal-frozen"}
}

func TestPersonalReplayRetainsDeletedChainAndExplicitSelection(t *testing.T) {
	s, _ := variableService(t)
	personal, err := s.PersonalEnvironment(t.Context(), admin())
	if err != nil {
		t.Fatal(err)
	}
	seedLegacyVariableReference(t, s, admin(), personal.ID, "TOOLS_KEY", "ROOT", true)
	saveVariable(t, s, admin(), personal.ID, "ROOT", literal("frozen-personal"), true, 0)
	saveVariable(t, s, admin(), "default", "TOOLS_KEY", literal("wrong-platform"), true, 0)
	request := typedPersonalRequest(t, s)
	first, err := s.ResolvePersonalForUse(t.Context(), admin(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteVariable(t.Context(), admin(), ec.DeleteVariableRequest{EnvironmentID: personal.ID, Key: "ROOT", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	replay, err := s.ResolvePersonalForUse(t.Context(), admin(), request)
	if err != nil || replay.Digest != first.Digest || string(replay.RenderedContent) != string(first.RenderedContent) || replay.EnvironmentID != personal.ID {
		t.Fatalf("personal replay lost its frozen selection: %v", err)
	}
	request.UseID = "fresh-missing"
	if _, err = s.ResolvePersonalForUse(t.Context(), admin(), request); !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("new personal use fell back to platform: %v", err)
	}
	request.EnvironmentID, request.UseID = personal.ID, "explicit-missing"
	if _, err = s.ResolvePersonalForUse(t.Context(), admin(), request); !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("explicit personal selection fell back: %v", err)
	}
	request.EnvironmentID, request.UseID = "personal:someone-else", "forbidden"
	if _, err = s.ResolvePersonalForUse(t.Context(), admin(), request); !errors.Is(err, ec.ErrNotFound) {
		t.Fatalf("missing explicit environment was replaced: %v", err)
	}
}

func TestVariableReadFailureCannotBecomeMissingOrPersonalFallback(t *testing.T) {
	for _, kind := range []ec.ArtifactKind{"", ec.VariableKind} {
		t.Run(string(kind), func(t *testing.T) {
			s, repository := variableService(t)
			personal, err := s.PersonalEnvironment(t.Context(), admin())
			if err != nil {
				t.Fatal(err)
			}
			saveVariable(t, s, admin(), personal.ID, "TOOLS_KEY", literal("personal"), true, 0)
			request := typedPersonalRequest(t, s)
			unavailable := errors.New("variable storage offline")
			ec.SetRepository(s, variableReadFailure{Repository: repository, kind: kind, err: unavailable})
			if _, err = s.ListVariables(t.Context(), admin(), personal.ID); !errors.Is(err, unavailable) {
				t.Fatalf("variable read failure hidden: %v", err)
			}
			if _, err = s.ResolvePersonalForUse(t.Context(), admin(), request); !errors.Is(err, unavailable) {
				t.Fatalf("runtime read failure hidden: %v", err)
			}
			if _, err = repository.GetSnapshotByUseID(t.Context(), admin().SubjectID, request.UseID); !errors.Is(err, ec.ErrNotFound) {
				t.Fatal("failed use persisted a snapshot")
			}
		})
	}
}

func TestPersonalReplayReadFailureDoesNotCreateAnotherSelection(t *testing.T) {
	s, repository := variableService(t)
	request := typedPersonalRequest(t, s)
	unavailable := errors.New("snapshot storage offline")
	ec.SetRepository(s, snapshotReadFailure{Repository: repository, err: unavailable})
	if _, err := s.ResolvePersonalForUse(t.Context(), admin(), request); !errors.Is(err, unavailable) {
		t.Fatalf("snapshot read failure became fresh resolution: %v", err)
	}
	if _, err := repository.GetEnvironment(t.Context(), ec.PersonalEnvironmentID(admin().SubjectID)); !errors.Is(err, ec.ErrNotFound) {
		t.Fatal("failed snapshot lookup created a personal environment")
	}
}

func TestVariableMutationRequiresOwnerValidKeyAndAtomicRepository(t *testing.T) {
	s, repository := variableService(t)
	member := iam.Principal{SubjectID: "member"}
	if _, err := s.ListVariables(t.Context(), member, "default"); !errors.Is(err, ec.ErrForbidden) {
		t.Fatal("catalog visibility granted variable reads")
	}
	if _, err := s.SaveVariable(t.Context(), member, ec.SaveVariableRequest{EnvironmentID: "default", Key: "KEY", Binding: literal("value")}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatal("catalog visibility granted variable writes")
	}
	if err := s.DeleteVariable(t.Context(), member, ec.DeleteVariableRequest{EnvironmentID: "default", Key: "KEY"}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatal("catalog visibility granted variable deletion")
	}
	for _, key := range []string{"", "bad-key"} {
		if _, err := s.SaveVariable(t.Context(), admin(), ec.SaveVariableRequest{EnvironmentID: "default", Key: key, Binding: literal("value")}); !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("invalid key accepted: %q %v", key, err)
		}
		if err := s.DeleteVariable(t.Context(), admin(), ec.DeleteVariableRequest{EnvironmentID: "default", Key: key}); !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("invalid deletion key accepted: %q %v", key, err)
		}
	}
	// The compatibility Repository lacks the per-environment atomic mutation extension.
	ec.SetRepository(s, struct{ ec.Repository }{repository})
	if _, err := s.SaveVariable(t.Context(), admin(), ec.SaveVariableRequest{EnvironmentID: "default", Key: "KEY", Binding: literal("value")}); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("non-atomic variable write allowed: %v", err)
	}
	if err := s.DeleteVariable(t.Context(), admin(), ec.DeleteVariableRequest{EnvironmentID: "default", Key: "KEY"}); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("non-atomic variable delete allowed: %v", err)
	}
}

func TestVariableKeepAndDeleteFailuresPreserveCurrentValue(t *testing.T) {
	s, _ := variableService(t)
	saveVariable(t, s, admin(), "default", "VISIBLE", literal("unchanged"), false, 0)
	for _, key := range []string{"VISIBLE", "ABSENT"} {
		revision := uint64(0)
		if key == "VISIBLE" {
			revision = 1
		}
		_, err := s.SaveVariable(t.Context(), admin(), ec.SaveVariableRequest{EnvironmentID: "default", Key: key, Binding: binding.Value{Kind: "literal"}, ExpectedRevision: revision})
		if !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("omitted value retained a non-secret or missing literal: %v", err)
		}
	}
	if err := s.DeleteVariable(t.Context(), admin(), ec.DeleteVariableRequest{EnvironmentID: "default", Key: "ABSENT"}); !errors.Is(err, ec.ErrNotFound) {
		t.Fatalf("missing deletion accepted: %v", err)
	}
	if err := s.DeleteVariable(t.Context(), admin(), ec.DeleteVariableRequest{EnvironmentID: "default", Key: "VISIBLE", ExpectedRevision: 0}); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("stale delete accepted: %v", err)
	}
	unavailable := errors.New("encryption unavailable")
	ec.SetCipher(s, variableCipherFailure{Cipher: testCipher{}, err: unavailable})
	_, err := s.SaveVariable(t.Context(), admin(), ec.SaveVariableRequest{EnvironmentID: "default", Key: "VISIBLE", Binding: literal("replacement"), ExpectedRevision: 1})
	if !errors.Is(err, unavailable) {
		t.Fatalf("encryption failure hidden: %v", err)
	}
	ec.SetCipher(s, testCipher{})
	values, _, err := s.ResolveEnvironmentValues(t.Context(), admin(), "default", []string{"VISIBLE"})
	if err != nil || values["VISIBLE"] != "unchanged" {
		t.Fatal("rejected mutations changed the active value")
	}
}

func TestCorruptVariableStorageFailsClosedWithoutChangingRows(t *testing.T) {
	for _, raw := range []string{"not-json", `{"binding":{"kind":"envRef","key":"bad-key"}}`, "ciphertext-with-wrong-aad"} {
		t.Run(raw, func(t *testing.T) {
			s, repository := variableService(t)
			saveVariable(t, s, admin(), "default", "TOOLS_KEY", literal("original"), true, 0)
			repository.MutateValuesForTest(func(row ec.SecretValue) ec.SecretValue {
				if raw == "ciphertext-with-wrong-aad" {
					row.Ciphertext = raw
				} else {
					row.Ciphertext, _ = testCipher{}.Wrap(t.Context(), []byte(raw), ec.AAD(row.EnvironmentID, "", ec.VariableKind, "", row.Key))
				}
				return row
			})
			if _, err := s.ListVariables(t.Context(), admin(), "default"); err == nil {
				t.Fatal("corruption became a configured variable")
			}
			if _, _, err := s.ResolveEnvironmentValues(t.Context(), admin(), "default", []string{"TOOLS_KEY"}); err == nil {
				t.Fatal("corruption reached execution")
			}
			if _, err := s.SaveVariable(t.Context(), admin(), ec.SaveVariableRequest{EnvironmentID: "default", Key: "OTHER", Binding: literal("new")}); err == nil {
				t.Fatal("mutation ignored an unreadable prior graph")
			}
			if err := s.DeleteVariable(t.Context(), admin(), ec.DeleteVariableRequest{EnvironmentID: "default", Key: "TOOLS_KEY", ExpectedRevision: 1}); err == nil {
				t.Fatal("deletion ignored an unreadable prior graph")
			}
			if repository.ValueCount() != 1 {
				t.Fatal("failed mutations changed storage")
			}
		})
	}
}

func TestMCPCompiledBindingConflictsCannotProduceExecutionSnapshots(t *testing.T) {
	for name, source := range map[string]string{
		"server shape":        `"not-an-object"`,
		"binding shape":       `{"parameterBindings":[]}`,
		"duplicate query":     `{"query":{"key":"old"},"parameterBindings":{"query":{"key":{"kind":"literal","value":"new"}}}}`,
		"duplicate arguments": `{"args":["old"],"parameterBindings":{"args":[{"kind":"literal","value":"new"}]}}`,
		"query shape":         `{"parameterBindings":{"query":["wrong"]}}`,
		"unknown group":       `{"parameterBindings":{"unknown":{}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, repository := variableService(t)
			_, err := s.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", Content: json.RawMessage(`{"mcpServers":{"tools":` + source + `}}`)})
			if name == "server shape" {
				if !errors.Is(err, ec.ErrInvalid) {
					t.Fatalf("invalid server shape passed persistence validation: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			request := ec.ResolveRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", TemplateVersion: "current", UseID: "invalid-compile"}
			if _, err = s.ResolveForUse(t.Context(), admin(), request); !errors.Is(err, ec.ErrInvalid) {
				t.Fatalf("ambiguous binding compiled: %v", err)
			}
			if _, err = repository.GetSnapshotByUseID(t.Context(), admin().SubjectID, request.UseID); !errors.Is(err, ec.ErrNotFound) {
				t.Fatal("invalid binding produced a snapshot")
			}
		})
	}
}

func TestPersonalLiteralDefinitionDoesNotCreateOrReadPersonalVariables(t *testing.T) {
	s, repository := variableService(t)
	_, err := s.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", Content: json.RawMessage(`{"mcpServers":{"tools":{"parameterBindings":{"args":[{"kind":"literal","value":"{{env.NOT_A_REFERENCE}}"}]}}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	request := ec.ResolveRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", TemplateVersion: "current"}
	snapshot, err := s.ResolvePersonalForUse(t.Context(), admin(), request)
	if err != nil || snapshot.EnvironmentID != "default" || !strings.Contains(string(snapshot.RenderedContent), "{{env.NOT_A_REFERENCE}}") {
		t.Fatalf("literal reinterpreted as a personal reference: %v", err)
	}
	if _, err = repository.GetEnvironment(t.Context(), ec.PersonalEnvironmentID(admin().SubjectID)); !errors.Is(err, ec.ErrNotFound) {
		t.Fatal("literal-only definition created personal state")
	}
}
