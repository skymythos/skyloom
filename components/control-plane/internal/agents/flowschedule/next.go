package flowschedule

import (
	"fmt"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// MaxPreviewRuns is the largest number of activations that NextRuns returns.
const MaxPreviewRuns = 10

// parseCron checks an expression with the parser that saving and publishing a
// flow use, so a CronJob never gets an expression the flow could not save.
func parseCron(expression string) (automation.CronSchedule, error) {
	spec, err := automation.ParseCron(expression)
	if err != nil {
		return spec, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return spec, nil
}

// NextRuns returns up to count activations of a schedule that are later than
// after, at the times the CronJob fires (see automation.CronSchedule.Next). An
// empty timezone is UTC, as for the CronJob. The result is shorter than count
// when the expression stops firing within the search limit.
func NextRuns(expression, timezone string, after time.Time, count int) ([]time.Time, error) {
	if count < 1 || count > MaxPreviewRuns {
		return nil, fmt.Errorf("%w: count must be between 1 and %d", ErrInvalid, MaxPreviewRuns)
	}
	spec, err := parseCron(expression)
	if err != nil {
		return nil, err
	}
	if timezone == "" {
		timezone = "UTC"
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("%w: unknown timezone %q", ErrInvalid, timezone)
	}
	runs := make([]time.Time, 0, count)
	for len(runs) < count {
		next, ok := spec.Next(after, location)
		if !ok {
			break
		}
		runs = append(runs, next)
		after = next
	}
	return runs, nil
}
