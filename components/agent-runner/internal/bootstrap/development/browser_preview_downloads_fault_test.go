package development

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func TestBrowserDownloadImportKeepsRuntimeIdentityBoundary(t *testing.T) {
	t.Parallel()
	f := newDownloadImportFixture(t)
	for _, identity := range []struct {
		owner      string
		generation uint64
	}{{"other", 7}, {"owner", 8}} {
		importer := browserPreviewDownloadImporter(f.handler, identity.owner, identity.generation)
		if err := importer(t.Context(), "workspace", "thread", "browser-forged", "forged", nil); err == nil {
			t.Fatal("foreign identity imported a download")
		}
	}
	if _, err := os.Stat(filepath.Join(f.thread.RootPath, "artifacts", "browser-forged")); !os.IsNotExist(err) {
		t.Fatal("identity rejection touched artifacts")
	}
}

func TestBrowserDownloadImportRejectsInvalidInputBeforeFileAccess(t *testing.T) {
	t.Parallel()
	calls := 0
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ })
	for _, name := range []string{"", ".", "..", "../outside", "/absolute", "path\\file", "bad\x00name"} {
		if err := browserPreviewDownloadImporter(handler, "owner", 7)(t.Context(), "workspace", "thread", name, "guid", nil); err == nil {
			t.Fatalf("invalid name %q accepted", name)
		}
	}
	for _, importer := range []func() error{
		func() error {
			return browserPreviewDownloadImporter(nil, "owner", 7)(t.Context(), "w", "c", "result", "guid", nil)
		},
		func() error {
			return browserPreviewDownloadImporter(handler, "", 7)(t.Context(), "w", "c", "result", "guid", nil)
		},
		func() error {
			return browserPreviewDownloadImporter(handler, "owner", 0)(t.Context(), "w", "c", "result", "guid", nil)
		},
		func() error {
			return browserPreviewDownloadImporter(handler, "owner", 7)(t.Context(), "w", "c", "result", "", nil)
		},
	} {
		if err := importer(); err == nil {
			t.Fatal("missing import identity accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid download queried files")
	}
}

func TestBrowserDownloadImportRejectsUntrustedFileAPIResponses(t *testing.T) {
	for _, fault := range []string{"status", "json", "trailing", "overflow", "generation", "fence", "state", "result-id", "result-path"} {
		t.Run(fault, func(t *testing.T) {
			handler := downloadResponseFault(t, fault)
			if err := browserPreviewDownloadImporter(handler, "owner", 7)(t.Context(), "w", "c", "result", "guid", nil); err == nil {
				t.Fatal("untrusted file API response accepted")
			}
		})
	}
}

func downloadResponseFault(t *testing.T, fault string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			result := workspaceedit.FileEditResult{RequestID: "guid", Path: "result", Phase: workspaceedit.PhaseCompleted}
			if fault == "result-id" {
				result.RequestID = "other"
			}
			if fault == "result-path" {
				result.Path = "other"
			}
			_ = json.NewEncoder(w).Encode(result)
			return
		}
		switch fault {
		case "status":
			w.WriteHeader(http.StatusConflict)
			return
		case "json":
			_, _ = w.Write([]byte("invalid JSON"))
			return
		}
		control := workspaceedit.Control{State: "ready", Generation: 7, SourceFence: "source"}
		if fault == "generation" {
			control.Generation = 8
		}
		if fault == "fence" {
			control.SourceFence = ""
		}
		if fault == "state" {
			control.State = "closed"
		}
		_ = json.NewEncoder(w).Encode(control)
		if fault == "trailing" {
			_, _ = w.Write([]byte("{}"))
		}
		if fault == "overflow" {
			_, _ = w.Write([]byte(strings.Repeat("x", 65537)))
		}
	})
}
