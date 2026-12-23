package development

import "testing"

func TestBrowserPreviewPreparationProtectsColdDownloadActivity(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"downloading", "starting", "stopping"} {
		if !browserPreviewPreparing(state) {
			t.Fatal("preparation did not hold activity", state)
		}
	}
	for _, state := range []string{"stopped", "running", "failed"} {
		if browserPreviewPreparing(state) {
			t.Fatal("inactive state held activity", state)
		}
	}
}
