package gitconnector_test

import (
	"net/http"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

func TestMergeRequestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{{"120", 2 * time.Minute}, {now.Add(3 * time.Minute).Format(http.TimeFormat), 3 * time.Minute}, {"invalid", 0}, {"-1", 0}} {
		if got := gitconnector.RetryAfter(tc.value, now); got != tc.want {
			t.Errorf("%q got %v want %v", tc.value, got, tc.want)
		}
	}
}
