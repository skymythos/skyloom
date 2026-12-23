package developmentmetrics

import (
	"testing"
	"time"
)

func TestWindowHelpersNormalizeAndValidate(t *testing.T) {
	cases := []struct {
		window   string
		valid    bool
		norm     string
		duration time.Duration
	}{
		{"", true, Window15m, 15 * time.Minute},
		{Window15m, true, Window15m, 15 * time.Minute},
		{Window1h, true, Window1h, time.Hour},
		{"24h", false, Window15m, 15 * time.Minute},
		{" 15m", false, Window15m, 15 * time.Minute},
	}
	for _, tc := range cases {
		if got := ValidWindow(tc.window); got != tc.valid {
			t.Fatalf("ValidWindow(%q) = %v, want %v", tc.window, got, tc.valid)
		}
		if got := NormalizeWindow(tc.window); got != tc.norm {
			t.Fatalf("NormalizeWindow(%q) = %q, want %q", tc.window, got, tc.norm)
		}
		if got := WindowDuration(tc.window); got != tc.duration {
			t.Fatalf("WindowDuration(%q) = %v, want %v", tc.window, got, tc.duration)
		}
	}
}
