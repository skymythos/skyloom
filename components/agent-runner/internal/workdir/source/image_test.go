package source

import "testing"

func TestRunnerImageRequiresAnExactDigest(t *testing.T) {
	for _, image := range []string{"runner:latest", "runner@sha256:image", "@sha256:" + testNonce, "runner@sha256:" + testNonce + "a", "runner,name@sha256:" + testNonce, "runner@tag@sha256:" + testNonce} {
		if validRunnerImage(image) {
			t.Errorf("accepted unpinned image %q", image)
		}
	}
	if !validRunnerImage("registry.example/runner@sha256:" + testNonce) {
		t.Fatal("rejected digest-pinned image")
	}
}
