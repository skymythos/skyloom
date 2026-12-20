package capabilityhttp

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

const uploadPath = "/api/v1/marketplace/asset-upload-package"

func uploadBody(archive string) string {
	return `{"assetId":"asset-a","scope":"workspace","expectedRevision":3,"packageBase64":"` + archive + `"}`
}

func TestMarketplaceUploadPackage(t *testing.T) {
	marketplace := &fakeMarketplace{}
	handler := New(Config{Marketplace: marketplace})
	admin := iam.Principal{SubjectID: "admin", WorkspaceIDs: []string{"workspace-a"}}
	archive := []byte("PK zip bytes")

	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, uploadPath, uploadBody(base64.StdEncoding.EncodeToString(archive)), admin, "upload-1"), http.StatusOK, "ok")
	if marketplace.upload.AssetID != "asset-a" || marketplace.upload.Scope != assetlibrary.ScopeWorkspace || marketplace.upload.ExpectedRevision != 3 || !bytes.Equal(marketplace.upload.Archive, archive) {
		t.Fatalf("upload request = %#v", marketplace.upload)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, uploadPath, uploadBody("%%%"), admin, "upload-2"), http.StatusBadRequest, "marketplace.package.invalid")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, uploadPath, `{"unexpected":true}`, admin, "upload-3"), http.StatusBadRequest, "http.invalid_request")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, uploadPath, uploadBody("eA=="), admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, uploadPath, "", admin, ""), http.StatusMethodNotAllowed, "request.method_not_allowed")

	large := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 2<<20))
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, uploadPath, uploadBody(large), admin, "upload-4"), http.StatusOK, "ok")
	if len(marketplace.upload.Archive) != 2<<20 {
		t.Fatalf("large upload size = %d", len(marketplace.upload.Archive))
	}
}

func TestRoutesDispatchMutationsAndRejectUnknownPaths(t *testing.T) {
	handler := New(Config{Capabilities: &fakeCapabilities{}})
	admin := iam.Principal{SubjectID: "admin", WorkspaceIDs: []string{"workspace-a"}}
	body := `{"scope":"workspace_private","workspaceId":"workspace-a","kind":"skill","name":"tool","version":"1.0.0","expectedTagRevision":0}`
	for _, path := range []string{"/api/v1/capability/deprecate", "/api/v1/capability/yank"} {
		assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, path, body, admin, "mutate-1"), http.StatusOK, "ok")
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/capability/unknown", "", admin, ""), http.StatusNotFound, "request.not_found")
}

func TestMarketplaceUploadPackageReportsIssues(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", WorkspaceIDs: []string{"workspace-a"}}
	issue := skillbundle.ValidationIssue{Code: skillbundle.CodeMissingCommands, Path: "bin/", Message: "CLI package needs at least one command file under bin/"}
	cases := map[string]struct {
		err    error
		status int
		code   string
	}{
		"package issue":     {&assetlibrary.PackageError{Issues: []skillbundle.ValidationIssue{issue}}, http.StatusBadRequest, "marketplace.package.invalid"},
		"store unavailable": {assetlibrary.ErrPackageStoreUnavailable, http.StatusServiceUnavailable, "marketplace.package.unavailable"},
		"forbidden":         {assetlibrary.ErrForbidden, http.StatusForbidden, "auth.forbidden"},
		"store failure":     {errors.New("s3 down"), http.StatusInternalServerError, "marketplace.asset.operation_failed"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			handler := New(Config{Marketplace: &fakeMarketplace{uploadErr: test.err}})
			recorder := serveCapability(handler, http.MethodPost, uploadPath, uploadBody("eA=="), admin, "upload-1")
			assertCapabilityEnvelope(t, recorder, test.status, test.code)
			if test.code == "marketplace.package.invalid" && (!strings.Contains(recorder.Body.String(), issue.Message) || !strings.Contains(recorder.Body.String(), `"issues"`)) {
				t.Fatalf("body lacks the issue: %s", recorder.Body.String())
			}
		})
	}
	unavailable := New(Config{})
	assertCapabilityEnvelope(t, serveCapability(unavailable, http.MethodPost, uploadPath, uploadBody("eA=="), admin, "upload-1"), http.StatusServiceUnavailable, "marketplace.asset.unavailable")
}
