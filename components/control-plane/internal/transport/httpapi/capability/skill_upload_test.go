package capabilityhttp

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func TestSkillZIPUploadUsesRegisteredJSONRoute(t *testing.T) {
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{SkillWorkspace: service})
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, err := writer.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte("---\nname: review\ndescription: Review changes\nversion: 1.0.0\n---\n\n# Review\n")); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := skillworkspace.UploadZIPRequest{Scope: capabilityregistry.ScopePublic, WorkspaceID: "platform", Name: "review", DisplayName: "Review", Owner: "Platform", Filename: "review.zip", ArchiveBase64: base64.StdEncoding.EncodeToString(archive.Bytes())}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{"platform"}}
	send := func(principal identity.Principal, status int, code string) {
		t.Helper()
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/skill-draft-upload-zip", string(body), principal, "upload"), status, code)
	}
	send(identity.Principal{}, http.StatusUnauthorized, "auth.unauthenticated")
	send(admin, http.StatusCreated, "ok")
	send(admin, http.StatusCreated, "ok")
	request.Scope = capabilityregistry.ScopeWorkspace
	request.WorkspaceID = "unmanaged-workspace"
	send(admin, http.StatusForbidden, "auth.forbidden")
}

func TestSkillDraftDeleteFileAcceptsDirectoryPathAndRejectsInvalidContracts(t *testing.T) {
	repository := skillworkspacetest.NewMemoryRepository()
	service, err := skillworkspace.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{"platform"}}
	seed := skillworkspace.Draft{
		ID:          "workspace_private:platform:skill:security-best-practices",
		Scope:       capabilityregistry.ScopeWorkspace,
		WorkspaceID: "platform",
		OwnerUserID: admin.SubjectID,
		Name:        "security-best-practices",
		DisplayName: "Security Best Practices",
		Owner:       "Platform",
		SourceKind:  skillworkspace.SourceZIP,
		Files: []skillworkspace.File{
			{Path: "SKILL.md", Data: []byte("---\nname: security-best-practices\ndescription: Security\n---\n\n# Security\n"), Mode: 0o644},
			{Path: "references/", Mode: uint32(os.ModeDir | 0o755)},
			{Path: "references/guide.md", Data: []byte("# Guide\n"), Mode: 0o644},
		},
	}
	stored, err := repository.Store(t.Context(), seed, 0)
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{SkillWorkspace: service})

	body, err := json.Marshal(skillworkspace.DeleteFileRequest{
		WorkspaceID:      "platform",
		CapabilityID:     stored.ID,
		Path:             "references/",
		ExpectedRevision: stored.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/skill-draft-delete-file", string(body), admin, "delete-dir"), http.StatusOK, "ok")

	updated, err := service.Get(t.Context(), admin, skillworkspace.GetRequest{WorkspaceID: "platform", CapabilityID: stored.ID})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || len(updated.Files) != 1 || updated.Files[0].Path != "SKILL.md" {
		t.Fatalf("draft after directory delete = %#v", updated)
	}

	for _, invalid := range []string{"../", "SKILL.md/", "/references/"} {
		invalidBody, marshalErr := json.Marshal(skillworkspace.DeleteFileRequest{
			WorkspaceID:      "platform",
			CapabilityID:     stored.ID,
			Path:             invalid,
			ExpectedRevision: updated.Revision,
		})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/skill-draft-delete-file", string(invalidBody), admin, "delete-invalid"), http.StatusBadRequest, "http.invalid_request")
	}
}
