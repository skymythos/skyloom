package flowschedule

import (
	"errors"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// runsOf formats the activations in RFC 3339 with the offset of the timezone.
func runsOf(t *testing.T, expression, timezone, after string, count int) []string {
	t.Helper()
	start, err := time.Parse(time.RFC3339, after)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := NextRuns(expression, timezone, start, count)
	if err != nil {
		t.Fatalf("%q: %v", expression, err)
	}
	values := make([]string, len(runs))
	for i, run := range runs {
		values[i] = run.Format(time.RFC3339)
	}
	return values
}

func equalRuns(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// The field walk and daylight-saving cases are tested with
// automation.CronSchedule.Next; these cases cover the preview wrapper.
func TestNextRunsUsesTheTimezoneAndStopsWhenTheExpressionNeverFires(t *testing.T) {
	equalRuns(t, runsOf(t, "0 9 * * 1-5", "Asia/Shanghai", "2026-10-09T10:00:00+08:00", 2),
		"2026-10-12T09:00:00+08:00", "2026-10-13T09:00:00+08:00")
	equalRuns(t, runsOf(t, "0 9 * * *", "", "2026-10-09T10:00:00Z", 1), "2026-10-10T09:00:00Z")
	if got := runsOf(t, "0 0 30 2 *", "UTC", "2026-10-09T00:00:00Z", 5); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestNextRunsRefusesInvalidInput(t *testing.T) {
	now := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		cron, timezone string
		count          int
	}{
		{"0 9 * * MON", "UTC", 5}, {"0 9 * *", "UTC", 5}, {"*/0 * * * *", "UTC", 5}, {"0 9-8 * * *", "UTC", 5},
		{"0 9 * * *", "Mars/Olympus", 5}, {"0 9 * * *", "UTC", 0}, {"0 9 * * *", "UTC", MaxPreviewRuns + 1},
	} {
		if _, err := NextRuns(tc.cron, tc.timezone, now, tc.count); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q %q %d was accepted: %v", tc.cron, tc.timezone, tc.count, err)
		}
	}
}

func TestParseCronMarksTheFlowScheduleRequestInvalid(t *testing.T) {
	if _, err := parseCron("0 9 * * MON"); !errors.Is(err, ErrInvalid) || !errors.Is(err, automation.ErrInvalidCron) {
		t.Fatalf("got %v", err)
	}
}
