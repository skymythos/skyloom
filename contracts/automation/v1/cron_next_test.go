package automation

import (
	"testing"
	"time"
)

// runsOf formats up to count the activations in RFC 3339 with the offset of the timezone.
func runsOf(t *testing.T, expression, timezone, after string, count int) []string {
	t.Helper()
	start, err := time.Parse(time.RFC3339, after)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := ParseCron(expression)
	if err != nil {
		t.Fatalf("%q: %v", expression, err)
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		t.Fatal(err)
	}
	values := []string{}
	for len(values) < count {
		next, ok := spec.Next(start, location)
		if !ok {
			break
		}
		values = append(values, next.Format(time.RFC3339))
		start = next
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

func TestCronNextFollowsTheFieldsInTheTimezone(t *testing.T) {
	for _, tc := range []struct {
		name, cron, timezone, after string
		want                        []string
	}{
		{"weekday range skips the weekend", "0 9 * * 1-5", "Asia/Shanghai", "2026-10-09T10:00:00+08:00",
			[]string{"2026-10-12T09:00:00+08:00", "2026-10-13T09:00:00+08:00", "2026-10-14T09:00:00+08:00"}},
		{"star step", "*/15 * * * *", "UTC", "2026-10-09T10:07:30Z",
			[]string{"2026-10-09T10:15:00Z", "2026-10-09T10:30:00Z", "2026-10-09T10:45:00Z", "2026-10-09T11:00:00Z"}},
		{"value step runs to the field maximum", "5/20 * * * *", "UTC", "2026-10-09T10:00:00Z",
			[]string{"2026-10-09T10:05:00Z", "2026-10-09T10:25:00Z", "2026-10-09T10:45:00Z", "2026-10-09T11:05:00Z"}},
		{"range step", "0 8-12/2 * * *", "UTC", "2026-10-09T09:00:00Z",
			[]string{"2026-10-09T10:00:00Z", "2026-10-09T12:00:00Z", "2026-10-10T08:00:00Z"}},
		{"lists with a star weekday", "0 0,12 1,15 * *", "UTC", "2026-10-09T00:00:00Z",
			[]string{"2026-10-15T00:00:00Z", "2026-10-15T12:00:00Z", "2026-11-01T00:00:00Z", "2026-11-01T12:00:00Z"}},
		{"both day fields restricted match either", "0 9 13 * 5", "UTC", "2026-10-09T10:00:00Z",
			[]string{"2026-10-13T09:00:00Z", "2026-10-16T09:00:00Z", "2026-10-23T09:00:00Z"}},
		{"a day step is not a star", "0 0 */2 * 1", "UTC", "2026-10-09T12:00:00Z",
			[]string{"2026-10-11T00:00:00Z", "2026-10-12T00:00:00Z", "2026-10-13T00:00:00Z", "2026-10-15T00:00:00Z"}},
		{"question mark is a star", "30 9 ? * 1", "UTC", "2026-10-09T00:00:00Z",
			[]string{"2026-10-12T09:30:00Z", "2026-10-19T09:30:00Z"}},
		{"month and leap day", "0 0 29 2 *", "UTC", "2026-10-09T00:00:00Z",
			[]string{"2028-02-29T00:00:00Z"}},
		{"every minute starts after the current minute", "* * * * *", "UTC", "2026-10-09T10:00:00Z",
			[]string{"2026-10-09T10:01:00Z", "2026-10-09T10:02:00Z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			equalRuns(t, runsOf(t, tc.cron, tc.timezone, tc.after, len(tc.want)), tc.want...)
		})
	}
}

// The CronJob controller uses robfig/cron: a skipped wall-clock time does not
// fire on that day, and a repeated wall-clock time fires twice.
func TestCronNextAcrossDaylightSavingChanges(t *testing.T) {
	equalRuns(t, runsOf(t, "30 2 * * *", "America/New_York", "2026-03-07T03:00:00-05:00", 2),
		"2026-03-09T02:30:00-04:00", "2026-03-10T02:30:00-04:00")
	equalRuns(t, runsOf(t, "30 1 * * *", "America/New_York", "2026-10-31T12:00:00-04:00", 3),
		"2026-11-01T01:30:00-04:00", "2026-11-01T01:30:00-05:00", "2026-11-02T01:30:00-05:00")
	equalRuns(t, runsOf(t, "0 9 * * *", "America/New_York", "2026-03-07T12:00:00-05:00", 2),
		"2026-03-08T09:00:00-04:00", "2026-03-09T09:00:00-04:00")
	// Santiago moves the clock at midnight: 2026-09-06 starts at 01:00.
	equalRuns(t, runsOf(t, "0 12 * * *", "America/Santiago", "2026-09-05T13:00:00-04:00", 2),
		"2026-09-06T12:00:00-03:00", "2026-09-07T12:00:00-03:00")
}

func TestCronNextStopsWhenTheExpressionNeverFires(t *testing.T) {
	if got := runsOf(t, "0 0 30 2 *", "UTC", "2026-10-09T00:00:00Z", 5); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
