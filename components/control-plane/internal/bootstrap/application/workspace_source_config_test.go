package application

import (
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceSourceConfigurationDefaultsToEmptyPlatformAllowlists(t *testing.T) {
	t.Parallel()
	var queried []string
	drivers, images, err := workspaceSourceConfiguration(func(key string) (string, bool) {
		queried = append(queried, key)
		if strings.Contains(key, "RUNTIME") || strings.Contains(key, "PERSONAL") {
			t.Fatalf("configuration read non-platform key %q", key)
		}
		return "", false
	})
	if err != nil || len(drivers) != 0 || len(images) != 0 {
		t.Fatalf("config=%v/%v err=%v", drivers, images, err)
	}
	want := []string{"FUSION_WORKSPACE_SOURCE_CSI_DRIVERS", "FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES"}
	if !reflect.DeepEqual(queried, want) {
		t.Fatalf("lookup keys=%v want %v", queried, want)
	}
}

func TestWorkspaceSourceConfigurationValidatesAndDeduplicatesPlatformValues(t *testing.T) {
	t.Parallel()
	runner := "registry.example/fusion/runner@sha256:" + strings.Repeat("a", 64)
	values := map[string]string{
		"FUSION_WORKSPACE_SOURCE_CSI_DRIVERS":   " csi.example.io, disk.csi.example.io, csi.example.io ",
		"FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES": " " + runner + "," + runner + " ",
	}
	drivers, images, err := workspaceSourceConfiguration(func(key string) (string, bool) { value, ok := values[key]; return value, ok })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(drivers, []string{"csi.example.io", "disk.csi.example.io"}) || !reflect.DeepEqual(images, []string{runner}) {
		t.Fatalf("config=%v/%v", drivers, images)
	}
}

func TestWorkspaceSourceConfigurationRejectsInvalidAndEmptyEntries(t *testing.T) {
	t.Parallel()
	cases := []struct{ key, value string }{
		{"FUSION_WORKSPACE_SOURCE_CSI_DRIVERS", ",csi.example.io"},
		{"FUSION_WORKSPACE_SOURCE_CSI_DRIVERS", "csi.example.io,,disk.csi.example.io"},
		{"FUSION_WORKSPACE_SOURCE_CSI_DRIVERS", "bad/name"},
		{"FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES", ",registry.example/runner@sha256:" + strings.Repeat("a", 64)},
		{"FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES", "registry.example/runner:latest"},
		{"FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES", "registry.example/runner@sha256:" + strings.Repeat("a", 63)},
	}
	for _, test := range cases {
		t.Run(test.key+"/"+test.value[:min(12, len(test.value))], func(t *testing.T) {
			if _, _, err := workspaceSourceConfiguration(func(key string) (string, bool) { return test.value, key == test.key }); err == nil {
				t.Fatalf("invalid configuration %q was accepted", test.value)
			}
		})
	}
}
