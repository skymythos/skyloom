package application

import "testing"

func TestWorkspaceSourceLocalConfiguration(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, provisioners, root string
		valid                    bool
	}{
		{"disabled", "", "", true},
		{"enabled", "rancher.io/local-path", "/var/lib/rancher/k3s/storage", true},
		{"deduplicated", "rancher.io/local-path,rancher.io/local-path", "/storage", true},
		{"unknown", "other", "/storage", false},
		{"root-only", "", "/storage", false},
		{"missing-root", "rancher.io/local-path", "", false},
		{"relative", "rancher.io/local-path", "storage", false},
		{"traversal", "rancher.io/local-path", "/root/../storage", false},
		{"host-root", "rancher.io/local-path", "/", false},
		{"nul", "rancher.io/local-path", "/root\x00", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			provisioners, root, err := workspaceSourceLocalConfiguration(func(key string) (string, bool) {
				if key == "FUSION_WORKSPACE_SOURCE_LOCAL_PROVISIONERS" {
					return test.provisioners, true
				}
				return test.root, true
			})
			if (err == nil) != test.valid {
				t.Fatal(err)
			}
			if test.valid && test.root != "" && (root != test.root || len(provisioners) != 1) {
				t.Fatal(provisioners, root)
			}
		})
	}
}
