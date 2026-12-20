package assetlibrary_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestManagedRoleToolPoliciesAreBoundToExactMCPVersion(t *testing.T) {
	const binding = "mcp/issue-search@2.0.0"
	raw := strings.Replace(string(managedRoleContent()), `,"capabilityRefs":`, `,"mcpToolPolicies":{"mcp/issue-search@2.0.0":{"write":"deny"}},"capabilityRefs":`, 1)
	parsed, err := assetlibrary.ParseAgentContent([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(parsed.ManagedRole)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := assetlibrary.ParseAgentContent(stored)
	if err != nil || restored.ManagedRole.MCPToolPolicies[binding]["write"] != "deny" {
		t.Fatalf("lost tool restrictions: %s, %v", stored, err)
	}
	if _, err := assetlibrary.ParseAgentContent([]byte(strings.Replace(raw, binding, "mcp/issue-search@1.0.0", 1))); err == nil {
		t.Fatal("accepted stale tool restrictions")
	}
}

func TestManagedRoleRolesValidateAndPreserveJSONPresenceThroughRelease(t *testing.T) {
	withoutRoles := managedRoleContent()
	withEmptyRoles := []byte(strings.Replace(string(withoutRoles), `,"capabilityRefs":`, `,"roles":[],"capabilityRefs":`, 1))
	withRoles := []byte(strings.Replace(string(withoutRoles), `,"capabilityRefs":`, `,"roles":["architect","developer","reviewer","tester","operator","role-custom-1"],"capabilityRefs":`, 1))

	parsedWithoutRoles, err := assetlibrary.ParseAgentContent(withoutRoles)
	if err != nil || parsedWithoutRoles.ManagedRole.Roles != nil {
		t.Fatalf("legacy roles = %#v, %v", parsedWithoutRoles.ManagedRole, err)
	}
	parsedEmptyRoles, err := assetlibrary.ParseAgentContent(withEmptyRoles)
	if err != nil || parsedEmptyRoles.ManagedRole.Roles == nil || len(parsedEmptyRoles.ManagedRole.Roles) != 0 {
		t.Fatalf("explicit empty roles = %#v, %v", parsedEmptyRoles.ManagedRole, err)
	}
	parsedRoles, err := assetlibrary.ParseAgentContent(withRoles)
	if err != nil || !reflect.DeepEqual(parsedRoles.ManagedRole.Roles, []string{"architect", "developer", "reviewer", "tester", "operator", "role-custom-1"}) {
		t.Fatalf("roles = %#v, %v", parsedRoles.ManagedRole, err)
	}

	tooMany := make([]string, 65)
	for index := range tooMany {
		tooMany[index] = "role-" + strings.Repeat("a", 2) + string(rune('a'+index%26)) + string(rune('0'+index/26))
	}
	tooManyJSON, _ := json.Marshal(tooMany)

	for name, invalid := range map[string]string{
		"reserved-all":           `"roles":["all"]`,
		"reserved-uncategorized": `"roles":["uncategorized"]`,
		"reserved-mine":          `"roles":["mine"]`,
		"uppercase":              `"roles":["Architect"]`,
		"underscore":             `"roles":["custom_role"]`,
		"empty-id":               `"roles":[""]`,
		"too-long-id":            `"roles":["` + strings.Repeat("a", 65) + `"]`,
		"double-hyphen":          `"roles":["role--1"]`,
		"too-many":               `"roles":` + string(tooManyJSON),
		"duplicate":              `"roles":["reviewer","reviewer"]`,
		"null":                   `"roles":null`,
		"non-array":              `"roles":"reviewer"`,
		"non-string":             `"roles":["reviewer",1]`,
	} {
		t.Run(name, func(t *testing.T) {
			content := []byte(strings.Replace(string(withoutRoles), `"capabilityRefs":`, invalid+`,"capabilityRefs":`, 1))
			if _, parseErr := assetlibrary.ParseAgentContent(content); !errors.Is(parseErr, assetlibrary.ErrInvalidAgentCard) {
				t.Fatalf("invalid roles accepted: %s: %v", content, parseErr)
			}
		})
	}

	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	if err = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "role-presence", DisplayName: "Role Presence", Content: withEmptyRoles})
	if err != nil {
		t.Fatal(err)
	}
	assertRolesJSON(t, created.Draft.Content, true, []string{})
	published, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if len(published.Releases) != 1 {
		t.Fatalf("releases = %#v", published.Releases)
	}
	assertRolesJSON(t, published.Releases[0].Content, true, []string{})

	legacy, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "legacy-role-presence", DisplayName: "Legacy Role Presence", Content: withoutRoles})
	if err != nil {
		t.Fatal(err)
	}
	assertRolesJSON(t, legacy.Draft.Content, false, nil)
	legacyPublished, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: legacy.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: legacy.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertRolesJSON(t, legacyPublished.Releases[0].Content, false, nil)
}

func TestManagedRoleSpecJSONRoundTripPreservesRolesPresence(t *testing.T) {
	withoutRoles := managedRoleContent()
	withEmptyRoles := []byte(strings.Replace(string(withoutRoles), `,"capabilityRefs":`, `,"roles":[],"capabilityRefs":`, 1))
	withRoles := []byte(strings.Replace(string(withoutRoles), `,"capabilityRefs":`, `,"roles":["reviewer"],"capabilityRefs":`, 1))
	for name, content := range map[string][]byte{
		"absent":    withoutRoles,
		"empty":     withEmptyRoles,
		"non-empty": withRoles,
	} {
		t.Run(name, func(t *testing.T) {
			parsed, err := assetlibrary.ParseAgentContent(content)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(parsed.ManagedRole)
			if err != nil {
				t.Fatal(err)
			}
			wantPresent := name != "absent"
			assertRolesJSON(t, encoded, wantPresent, parsed.ManagedRole.Roles)
			roundTripped, err := assetlibrary.ParseAgentContent(encoded)
			if err != nil {
				t.Fatalf("round-trip parse: %v; content=%s", err, encoded)
			}
			if (roundTripped.ManagedRole.Roles == nil) != (parsed.ManagedRole.Roles == nil) || !reflect.DeepEqual(roundTripped.ManagedRole.Roles, parsed.ManagedRole.Roles) {
				t.Fatalf("round-trip roles = %#v, want %#v", roundTripped.ManagedRole.Roles, parsed.ManagedRole.Roles)
			}
		})
	}
}

func assertRolesJSON(t *testing.T, content []byte, present bool, want []string) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil {
		t.Fatal(err)
	}
	raw, exists := fields["roles"]
	if exists != present {
		t.Fatalf("roles presence = %v, want %v in %s", exists, present, content)
	}
	if !present {
		return
	}
	var got []string
	if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("roles = %#v, %v, want %#v", got, err, want)
	}
}

type managedCapabilityValidatorFunc func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error

func (validate managedCapabilityValidatorFunc) ValidateManagedRoleCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, references []assetlibrary.ManagedCapabilityReference) error {
	return validate(ctx, principal, workspaceID, references)
}

type managedModelValidatorFunc func(context.Context, identity.Principal, assetlibrary.ManagedModelRecommendation, string) error

func (validate managedModelValidatorFunc) ValidateManagedRoleModel(ctx context.Context, principal identity.Principal, recommendation assetlibrary.ManagedModelRecommendation, runtimeID string) error {
	return validate(ctx, principal, recommendation, runtimeID)
}

func TestManagedRoleContentKeepsOnlyModelSelection(t *testing.T) {
	content := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"managed-reviewer","description":"Reviews a change.","version":"1.0.0","instructions":"Review it.","defaultModel":{"gatewayId":"general","model":"reasoning"}}`)
	parsed, err := assetlibrary.ParseAgentContent(content)
	if err != nil || parsed.ManagedRole.DefaultModel.GatewayID != "general" {
		t.Fatalf("recommendations = %#v, %v", parsed.ManagedRole, err)
	}
	for _, invalid := range []string{
		strings.Replace(string(content), `"defaultModel":`, `"agentBot":{},"defaultModel":`, 1),
		strings.Replace(string(content), `"gatewayId":"general"`, `"gatewayId":" general"`, 1),
		strings.Replace(string(content), `"model":"reasoning"`, `"model":""`, 1),
	} {
		if _, err = assetlibrary.ParseAgentContent([]byte(invalid)); !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
			t.Fatalf("invalid recommendation accepted: %s", invalid)
		}
	}

	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	_ = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	}))
	var calls []string
	_ = service.SetAgentModelRecommendationValidator(managedModelValidatorFunc(func(_ context.Context, got identity.Principal, recommendation assetlibrary.ManagedModelRecommendation, runtimeID string) error {
		if got.SubjectID != owner.SubjectID {
			t.Fatal("publisher principal not preserved")
		}
		calls = append(calls, runtimeID+":"+recommendation.GatewayID+":"+recommendation.Model)
		return nil
	}))
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "recommended-reviewer", DisplayName: "Recommended Reviewer", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision}); err != nil {
		t.Fatal(err)
	}
	if want := []string{":general:reasoning"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("model validation calls = %#v, want %#v", calls, want)
	}
}

func TestManagedRoleRejectsRetiredCLIFields(t *testing.T) {
	for _, field := range []string{`"agentBot":{"runtimeId":"codex","gatewayId":"gateway","model":"primary"}`, `"agentBotOptions":[]`} {
		content := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"reviewer","version":"1.0.0","instructions":"Review.",` + field + `}`)
		if _, err := assetlibrary.ParseAgentContent(content); !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
			t.Fatalf("retired CLI field accepted: %s, %v", field, err)
		}
	}
}

func TestManagedRoleContentUsesExplicitDiscriminatorAndReleaseValidator(t *testing.T) {
	content := managedRoleContent()
	parsed, err := assetlibrary.ParseAgentContent(content)
	if err != nil || parsed.ExecutionKind != assetlibrary.AgentExecutionManagedRole || parsed.ManagedRole == nil || parsed.A2A != nil {
		t.Fatalf("parsed managed role = %#v, %v", parsed, err)
	}
	if len(parsed.ManagedRole.CapabilityRefs) != 2 || parsed.ManagedRole.CapabilityRefs[0].Version != "1.2.3" {
		t.Fatalf("managed refs = %#v", parsed.ManagedRole.CapabilityRefs)
	}

	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "managed-reviewer", DisplayName: "Managed Reviewer", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("promotion without capability validator = %v, want ErrInvalid", err)
	}
	called := false
	if err = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(_ context.Context, got identity.Principal, workspaceID string, references []assetlibrary.ManagedCapabilityReference) error {
		called = got.SubjectID == owner.SubjectID && workspaceID == "workspace-a" && len(references) == 2 && references[1].Kind == "mcp"
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil || !called || len(published.Releases) != 1 {
		t.Fatalf("managed promotion = %#v, called=%v, err=%v", published, called, err)
	}
}

func TestManagedRolePublishRevalidatesCapabilitiesInMaintenanceWorkspace(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "managed-publisher", DisplayName: "Managed Publisher", Content: managedRoleContent()})
	if err != nil {
		t.Fatal(err)
	}
	validationCalls := 0
	validationErr := error(nil)
	_ = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(_ context.Context, got identity.Principal, workspaceID string, references []assetlibrary.ManagedCapabilityReference) error {
		validationCalls++
		if got.SubjectID != owner.SubjectID || workspaceID != "workspace-a" || len(references) != 2 {
			t.Fatalf("validation input = %#v, %q, %#v", got, workspaceID, references)
		}
		return validationErr
	}))
	promoted, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	draftContent := []byte(strings.Replace(string(managedRoleContent()), `"version":"1.0.0"`, `"version":"1.1.0"`, 1))
	draft, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: draftContent, ExpectedRevision: promoted.Revision})
	if err != nil {
		t.Fatal(err)
	}
	validationErr = assetlibrary.ErrInvalid
	if _, err = service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "next", ExpectedRevision: draft.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("capability validation error = %v", err)
	}
	validationErr = nil
	if _, err = service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "next", ExpectedRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	if validationCalls != 3 {
		t.Fatalf("validation calls = %d, want promote plus two publishes", validationCalls)
	}
}

func TestManagedRoleContentRejectsFloatingAndA2AImpersonation(t *testing.T) {
	for name, content := range map[string][]byte{
		"floating version": []byte(strings.Replace(string(managedRoleContent()), `"version":"1.2.3"`, `"version":"latest"`, 1)),
		"raw digest":       []byte(strings.Replace(string(managedRoleContent()), `"digest":"sha256:`+strings.Repeat("a", 64)+`"`, `"digest":"`+strings.Repeat("a", 64)+`"`, 1)),
		"A2A fields":       []byte(strings.Replace(string(managedRoleContent()), `"instructions":"Review the requested change."`, `"instructions":"Review the requested change.","supportedInterfaces":[]`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := assetlibrary.ParseAgentContent(content); !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
				t.Fatalf("ParseAgentContent() error = %v", err)
			}
		})
	}
}

func managedRoleContent() []byte {
	digest := "sha256:" + strings.Repeat("a", 64)
	return []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"managed-reviewer","description":"Reviews a change using fixed capabilities.","version":"1.0.0","instructions":"Review the requested change.","capabilityRefs":[{"kind":"skill","name":"code-review","version":"1.2.3","digest":"` + digest + `"},{"kind":"mcp","name":"issue-search","version":"2.0.0","digest":"` + digest + `"}]}`)
}

func TestManagedCapabilityRequiredPolicyPreservesLegacyAndExplicitOptional(t *testing.T) {
	legacy, err := assetlibrary.ParseAgentContent(managedRoleContent())
	if err != nil {
		t.Fatal(err)
	}
	ref := legacy.ManagedRole.CapabilityRefs[0]
	if !ref.IsRequired() {
		t.Fatal("legacy dependency lost required policy")
	}
	optional := false
	legacy.ManagedRole.CapabilityRefs[0].Required = &optional
	raw, err := json.Marshal(legacy.ManagedRole)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := assetlibrary.ParseAgentContent(raw)
	if err != nil || parsed.ManagedRole.CapabilityRefs[0].IsRequired() {
		t.Fatalf("optional policy lost: %v", err)
	}
}

func TestManagedRoleDescriptionMayBeEmptyButMustBeString(t *testing.T) {
	for _, value := range []string{`""`, `"简介"`, `null`, `42`, `{}`} {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(managedRoleContent(), &fields); err != nil {
			t.Fatal(err)
		}
		fields["description"] = json.RawMessage(value)
		content, _ := json.Marshal(fields)
		_, err := assetlibrary.ParseAgentContent(content)
		valid := value == `""` || value == `"简介"`
		if (err == nil) != valid {
			t.Fatalf("description=%s err=%v", value, err)
		}
	}
}

func TestManagedRoleAvatarRoundTripAndValidation(t *testing.T) {
	original := managedRoleContent()
	presets := []string{"cloud-amber", "cloud-rose", "cloud-violet", "cloud-cyan", "cloud-lime", "cloud-blue"}
	for _, shape := range []string{"sphere", "cube", "capsule", "cylinder", "cone", "diamond"} {
		for _, color := range []string{"amber", "rose", "violet", "cyan", "lime", "blue"} {
			presets = append(presets, shape+"-"+color)
		}
	}
	for _, preset := range presets {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(original, &fields); err != nil {
			t.Fatal(err)
		}
		fields["avatarPreset"], _ = json.Marshal(preset)
		content, _ := json.Marshal(fields)
		parsed, err := assetlibrary.ParseAgentContent(content)
		if err != nil || parsed.ManagedRole.AvatarPreset != preset {
			t.Fatalf("parse %s: %+v %v", preset, parsed, err)
		}
		encoded, err := json.Marshal(parsed.ManagedRole)
		if err != nil {
			t.Fatal(err)
		}
		reparsed, err := assetlibrary.ParseAgentContent(encoded)
		if err != nil || reparsed.ManagedRole.AvatarPreset != preset {
			t.Fatalf("roundtrip lost avatar: %s %v", encoded, err)
		}
		if assetlibrary.ContentDigest(assetlibrary.KindAgent, original) == assetlibrary.ContentDigest(assetlibrary.KindAgent, content) {
			t.Fatal("avatar absent from release digest")
		}
	}
	for _, invalid := range []string{`"grok-bot"`, `"sphere-"`, `"-rose"`, `"sphere-rose-extra"`, `"cloud-orange"`, `""`, `null`, `12`} {
		content := strings.Replace(string(original), `"name":`, `"avatarPreset":`+invalid+`,"name":`, 1)
		if _, err := assetlibrary.ParseAgentContent([]byte(content)); !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
			t.Fatalf("invalid avatar accepted %s: %v", invalid, err)
		}
	}
	unknown := strings.Replace(string(original), `"name":`, `"unrecognizedAvatarField":"cloud-blue","name":`, 1)
	if _, err := assetlibrary.ParseAgentContent([]byte(unknown)); !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
		t.Fatal("unknown managed content field was silently discarded")
	}
}
