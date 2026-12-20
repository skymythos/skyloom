package v1alpha1

import "testing"

func TestManifestAttemptTimeoutIsOptionalAndExplicitValuesRemainStrict(t *testing.T) {
	for _, tc := range []struct {
		timeout string
		valid   bool
	}{{"", true}, {"PT45M", true}, {"PT2H", true}, {"PT0S", false}, {"-1", false}, {"45m", false}, {" ", false}} {
		t.Run(tc.timeout, func(t *testing.T) {
			manifest := validManifest()
			manifest.Spec.Flow.WorkNodes[0].AttemptBudget.Timeout = tc.timeout
			content, digest, err := Encode(manifest)
			if (err == nil) != tc.valid {
				t.Fatalf("timeout %q: Encode error = %v", tc.timeout, err)
			}
			if !tc.valid {
				return
			}
			decoded, err := DecodeStrict(content, digest)
			if err != nil || decoded.Spec.Flow.WorkNodes[0].AttemptBudget.Timeout != tc.timeout {
				t.Fatalf("timeout %q lost in round trip: %v", tc.timeout, err)
			}
		})
	}
}
