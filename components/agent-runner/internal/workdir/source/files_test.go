package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceDocumentsAreBoundedStrictAndSynced(t *testing.T) {
	root := t.TempDir()
	if err := writeDocument(root, "marker.json", map[string]string{"status": "ready"}); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]string
	if _, err := readDocument(filepath.Join(root, "marker.json"), &decoded); err != nil || decoded["status"] != "ready" {
		t.Fatalf("decoded=%v err=%v", decoded, err)
	}
	if err := os.WriteFile(filepath.Join(root, "strict.json"), []byte(`{"known":"ok","extra":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readDocument(filepath.Join(root, "strict.json"), &struct {
		Known string `json:"known"`
	}{}); err == nil {
		t.Fatal("unknown JSON field was accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "large.json"), []byte(`{"value":"`+strings.Repeat("x", maxSourceBytes)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readDocument(filepath.Join(root, "large.json"), &decoded); err == nil {
		t.Fatal("oversized source document was accepted")
	}
}

func TestExclusiveSourceDocumentCannotBeRecreated(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "consumption.json")
	value := map[string]string{"podUid": "pod-a"}
	if err := writeExclusiveDocument(name, value); err != nil {
		t.Fatal(err)
	}
	if err := writeExclusiveDocument(name, value); err == nil {
		t.Fatal("exclusive process consumption allowed a second write")
	}
	if err := writeDocument(root, "consumption", value); err != nil {
		t.Fatalf("replaceable document write: %v", err)
	}
}

func TestSourceDocumentStorageErrorsAreReturned(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing", "marker")
	if err := writeDocument(filepath.Dir(missing), filepath.Base(missing), map[string]bool{"ok": true}); err == nil {
		t.Fatal("writeDocument hid a missing directory")
	}
	if err := writeExclusiveDocument(missing, map[string]bool{"ok": true}); err == nil {
		t.Fatal("writeExclusiveDocument hid a missing directory")
	}
	if _, err := readDocument(missing, &struct{}{}); err == nil {
		t.Fatal("readDocument hid a missing file")
	}
}

func TestSourceDocumentMarshalAndPublicationErrorsAreReturned(t *testing.T) {
	root := t.TempDir()
	if err := writeDocument(root, "marshal", make(chan int)); err == nil {
		t.Fatal("writeDocument hid a JSON marshal error")
	}
	if err := writeExclusiveDocument(filepath.Join(root, "exclusive"), make(chan int)); err == nil {
		t.Fatal("writeExclusiveDocument hid a JSON marshal error")
	}
	if err := os.Mkdir(filepath.Join(root, "target"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeDocument(root, "target", map[string]bool{"ok": true}); err == nil {
		t.Fatal("writeDocument hid a failed atomic rename")
	}
	if _, err := os.Stat(filepath.Join(root, "target.pending")); err != nil {
		t.Fatalf("pending evidence was removed after publication failure: %v", err)
	}
	if err := writeDocument(root, "../escape", map[string]bool{"ok": true}); err == nil {
		t.Fatal("writeDocument allowed a path outside its root")
	}
}
