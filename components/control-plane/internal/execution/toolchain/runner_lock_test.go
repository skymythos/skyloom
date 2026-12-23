package toolchain

import (
	"reflect"
	"strings"
	"testing"
)

func TestRunnerLockProjectionRoundTrips(t *testing.T) {
	kinds := []Kind{Java, Go, Rust, Python, NodeJS, Maven, Gradle}
	components := make([]Component, 0, len(kinds))
	endpoints := make(map[Kind]string, len(kinds))
	for _, kind := range kinds {
		components = append(components, Component{
			Kind: kind, ReleaseID: string(kind) + "-approved", Version: "1.0.0", Platform: "linux/amd64",
			RunnerImageDigest: "sha256:" + strings.Repeat("a", 64), Activation: map[string]string{"PATH_" + strings.ToUpper(string(kind)): "/opt/" + string(kind)},
		})
		endpoints[kind] = "https://packages.example/" + string(kind)
	}
	lock := Lock{
		SchemaVersion: LockSchemaVersion, RepositoryRevision: strings.Repeat("b", 40), PolicyRevision: 7, Platform: "linux/amd64",
		Inputs: []Input{{Path: "go.mod", SHA256: "sha256:" + strings.Repeat("c", 64)}}, Components: components,
		SourceProfile: FrozenSourceProfile{ID: "enterprise", Revision: 3, Endpoints: endpoints, CredentialRef: "packages", CARef: "corp-ca"},
	}
	if err := lock.Validate(); err != nil {
		t.Fatalf("validate control-plane lock: %v", err)
	}
	runtimeLock := lock.ToRunnerLock()
	if err := runtimeLock.Validate(); err != nil {
		t.Fatalf("validate Runner contract lock: %v", err)
	}
	if restored := FromRunnerLock(runtimeLock); !reflect.DeepEqual(restored, lock) {
		t.Fatalf("round trip mismatch:\n got %#v\nwant %#v", restored, lock)
	}
}
