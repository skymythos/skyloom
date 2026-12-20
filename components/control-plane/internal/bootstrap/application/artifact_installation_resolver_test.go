package application

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestMarketplaceMCPInstallationRendersCurrentUsersHeaderIntoNativeCLI(t *testing.T) {
	t.Parallel()
	assets, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := identity.Principal{SubjectID: "owner", Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}, WorkspaceIDs: []string{"workspace-a"}}
	definition := []byte(`{"mcpServers":{"private-tools":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)
	created, err := assets.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "private-tools", DisplayName: "Private Tools", Content: definition})
	if err != nil {
		t.Fatal(err)
	}
	published, err := assets.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	cipher, _ := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	environments := sandboxprofiletest.NewMemoryRepository()
	service, _ := environmentconfig.New(environments, cipher, appenv.ArtifactAuthorizer{Agents: assets})
	if err = service.SetMCPTemplateSource(appenv.MarketplaceMCPTemplateSource{Assets: assets}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveArtifactValue(t.Context(), owner, environmentconfig.SaveValueRequest{EnvironmentID: artifactruntime.DefaultEnvironmentID, ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: published.ID, ArtifactVersion: "1.0.0", Key: "TOKEN", Value: "owner-private-token"}); err != nil {
		t.Fatal(err)
	}
	binding := artifactruntime.Binding{Kind: "mcp", ID: published.ID, Version: "1.0.0", TemplateVersion: "1.0.0"}
	resolver := newArtifactInstallationResolver(service, appenv.ArtifactAuthorizer{Agents: assets}, &installationSkillReader{})
	payload, err := resolver(t.Context(), owner, "workspace-a", "install-owner", &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{binding}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(published.Releases[0].Content), "owner-private-token") {
		t.Fatal("secret leaked into immutable release")
	}
	home, codexHome := t.TempDir(), ""
	codexHome = filepath.Join(home, ".codex")
	if err = os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("model = \"test\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = agentcli.MaterializeArtifactConfiguration(home, payload, map[string]string{"CODEX_HOME": codexHome}); err != nil {
		t.Fatal(err)
	}
	configured, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	if err != nil || !strings.Contains(string(configured), "owner-private-token") || !strings.Contains(string(configured), "https://mcp.example.test") {
		t.Fatalf("native CLI config=%s err=%v", configured, err)
	}
	other := identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace-b"}}
	if _, err = resolver(t.Context(), other, "workspace-b", "install-other", &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{binding}}); !errors.Is(err, environmentconfig.ErrForbidden) && !errors.Is(err, environmentconfig.ErrMissingKeys) {
		t.Fatalf("other user install=%v", err)
	}
}

func TestArtifactInstallationResolverInstallsSourceOnlySkillWithoutTemplate(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"engineering"}}
	authorizer := &installationAuthorizer{}
	reader := &installationSkillReader{bundle: capabilityregistry.InstallableSkillBundle{SHA256: "52b52e5b5bc3d238355561ad65e8be43c258d5aef13a526d384bb19918cce5ab", Files: []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: source\ndescription: source\n---\n")},
		{Path: "scripts/verify.sh", Mode: 0o755, Content: []byte("#!/bin/sh\nprintf source\n")},
		{Path: "assets/logo.bin", Mode: 0o644, Content: []byte{0x00, 0xff, 0x01}},
	}}}
	resolver := newArtifactInstallationResolver(installationRuntimeStub{}, authorizer, reader)
	binding := artifactruntime.Binding{Kind: "skill", ID: "public:global:skill:source", Version: "1.0.0"}
	payload, err := resolver(context.Background(), principal, "engineering", "personal-install:env:source", &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{binding}})
	if err != nil {
		t.Fatal(err)
	}
	if err := agentcli.ValidateInstallationConfiguration(payload); err != nil {
		t.Fatalf("source-only payload must be consumable by the Sandbox: %v", err)
	}
	if len(payload.Configurations) != 1 {
		t.Fatalf("configurations = %#v", payload.Configurations)
	}
	configuration := payload.Configurations[0]
	if configuration.SnapshotID != "" || configuration.SourceDigest != reader.bundle.SHA256 || configuration.Digest != artifactContentDigest(configuration.Content) {
		t.Fatalf("source configuration = %#v", configuration)
	}
	if len(authorizer.refs) != 1 || authorizer.refs[0].action != environmentconfig.ActionUse || reader.request != (capabilityregistry.ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: binding.ID, Version: binding.Version}) {
		t.Fatalf("authorization/source request = %#v / %#v", authorizer.refs, reader.request)
	}
	var document struct {
		Files []struct {
			Path          string `json:"path"`
			ContentBase64 string `json:"contentBase64"`
			Mode          uint32 `json:"mode"`
		} `json:"files"`
	}
	if err := json.Unmarshal(configuration.Content, &document); err != nil {
		t.Fatal(err)
	}
	files := map[string]struct {
		content []byte
		mode    uint32
	}{}
	for _, file := range document.Files {
		content, err := base64.StdEncoding.DecodeString(file.ContentBase64)
		if err != nil {
			t.Fatal(err)
		}
		files[file.Path] = struct {
			content []byte
			mode    uint32
		}{content: content, mode: file.Mode}
	}
	if file := files["SKILL.md"]; len(file.content) == 0 || file.mode != 0o600 {
		t.Fatalf("SKILL.md = %#v", file)
	}
	if file := files["scripts/verify.sh"]; file.mode != 0o700 || !bytes.Equal(file.content, []byte("#!/bin/sh\nprintf source\n")) {
		t.Fatalf("script = %#v", file)
	}
	if file := files["assets/logo.bin"]; file.mode != 0o600 || !bytes.Equal(file.content, []byte{0x00, 0xff, 0x01}) {
		t.Fatalf("binary = %#v", file)
	}
}

func TestArtifactInstallationResolverOverlaysTemplateOntoSkillSource(t *testing.T) {
	t.Parallel()
	binding := artifactruntime.Binding{Kind: "skill", ID: "public:global:skill:source", Version: "1.0.0", TemplateVersion: "2.0.0"}
	runtime := &installationRuntimePayloadStub{payload: artifactruntime.Payload{EnvironmentID: artifactruntime.DefaultEnvironmentID, Configurations: []artifactruntime.Configuration{{
		Binding:    binding,
		SnapshotID: "snapshot-template",
		Digest:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Content:    json.RawMessage(`{"files":[{"path":"SKILL.md","content":"template must not replace this"},{"path":"generated.json","content":"{\"enabled\":true}"}]}`),
	}}}}
	reader := &installationSkillReader{bundle: capabilityregistry.InstallableSkillBundle{SHA256: "52b52e5b5bc3d238355561ad65e8be43c258d5aef13a526d384bb19918cce5ab", Files: []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: source\ndescription: source\n---\n")},
		{Path: "scripts/run.sh", Mode: 0o755, Content: []byte("#!/bin/sh\nprintf source\n")},
	}}}
	resolver := newArtifactInstallationResolver(runtime, &installationAuthorizer{}, reader)
	payload, err := resolver(context.Background(), identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"engineering"}}, "engineering", "personal-install:env:overlay", &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{binding}})
	if err != nil {
		t.Fatal(err)
	}
	if err := agentcli.ValidateInstallationConfiguration(payload); err != nil {
		t.Fatalf("overlaid payload must be consumable by the Sandbox: %v", err)
	}
	configuration := payload.Configurations[0]
	if configuration.SnapshotID != "snapshot-template" || configuration.SourceDigest != reader.bundle.SHA256 || configuration.Digest != artifactContentDigest(configuration.Content) {
		t.Fatalf("overlay configuration = %#v", configuration)
	}
	if len(runtime.selections) != 1 || len(runtime.selections[0].Artifacts) != 1 || !reflect.DeepEqual(runtime.selections[0].Artifacts[0], binding) {
		t.Fatalf("template selection = %#v", runtime.selections)
	}
	var document struct {
		Files []json.RawMessage `json:"files"`
	}
	if err := json.Unmarshal(configuration.Content, &document); err != nil {
		t.Fatal(err)
	}
	contents := map[string]json.RawMessage{}
	for _, file := range document.Files {
		path, err := skillFilePath(file)
		if err != nil {
			t.Fatal(err)
		}
		contents[path] = file
	}
	var templateSkill struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(contents["SKILL.md"], &templateSkill); err != nil {
		t.Fatal(err)
	}
	if templateSkill.Content != "template must not replace this" {
		t.Fatalf("SKILL.md was not explicitly overlaid by template: %#v", templateSkill)
	}
	if _, ok := contents["generated.json"]; !ok {
		t.Fatal("template-only generated file was lost")
	}
}

func TestInstallationSourceFailureMapsRegistryErrorsToHTTPDomainErrors(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		input, want error
	}{
		{capabilityregistry.ErrNotFound, environmentconfig.ErrNotFound},
		{capabilityregistry.ErrYanked, environmentconfig.ErrNotFound},
		{capabilityregistry.ErrForbidden, environmentconfig.ErrForbidden},
		{capabilityregistry.ErrInvalid, environmentconfig.ErrInvalid},
	} {
		if got := installationSourceFailure(test.input); got != test.want {
			t.Errorf("installationSourceFailure(%v) = %v, want %v", test.input, got, test.want)
		}
	}
}

type installationRuntimeStub struct{}

func (installationRuntimeStub) ResolveRuntime(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error) {
	return artifactruntime.Payload{}, nil
}

type installationRuntimePayloadStub struct {
	payload    artifactruntime.Payload
	selections []artifactruntime.Selection
}

func (r *installationRuntimePayloadStub) ResolveRuntime(_ context.Context, _ identity.Principal, _ string, _ string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	r.selections = append(r.selections, artifactruntime.Selection{EnvironmentID: selection.EnvironmentID, Artifacts: append([]artifactruntime.Binding(nil), selection.Artifacts...)})
	return r.payload, nil
}

type installationAuthorization struct {
	ref    environmentconfig.ArtifactRef
	action environmentconfig.Action
}

type installationAuthorizer struct{ refs []installationAuthorization }

func (a *installationAuthorizer) AuthorizeArtifact(_ context.Context, _ identity.Principal, ref environmentconfig.ArtifactRef, action environmentconfig.Action) error {
	a.refs = append(a.refs, installationAuthorization{ref: ref, action: action})
	return nil
}

type installationSkillReader struct {
	bundle  capabilityregistry.InstallableSkillBundle
	request capabilityregistry.ReleaseBundleRequest
}

func (r *installationSkillReader) GetInstallableSkillBundle(_ context.Context, _ identity.Principal, request capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error) {
	r.request = request
	return r.bundle, nil
}
