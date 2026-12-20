package automation

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrInvalidCron marks an expression that ParseCron refuses.
var ErrInvalidCron = errors.New("invalid cron")

// cronBounds are the inclusive ranges of the five standard fields, in order.
var cronBounds = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}

// cronFieldNames label validation failures for the operator.
var cronFieldNames = [5]string{"minute", "hour", "day-of-month", "month", "day-of-week"}

// The field positions of a five-field expression.
const (
	fieldMinute = iota
	fieldHour
	fieldDay
	fieldMonth
	fieldWeekday
)

// CronSchedule is a compiled expression: one bit set for each field. The star
// flags follow robfig/cron, which the Kubernetes CronJob controller uses: a day
// field is a star when one of its terms starts with '*' or '?' and has no step
// larger than 1. When both day fields are restricted, a day matches either of
// them.
type CronSchedule struct {
	bits        [5]uint64
	dayStar     bool
	weekdayStar bool
}

// ParseCron accepts only the numeric five-field syntax: '*', '?' (day fields
// only, equivalent to '*'), single values, 'a-b' ranges, '*/n' and 'a-b/n'
// steps, and comma-separated lists of those. Named months and weekdays,
// '@daily' macros and the non-standard 'L'/'W'/'#' extensions are refused
// because the Python renderer, Kubernetes and this parser must agree exactly.
// Kubernetes is the authority that actually fires the CronJob; this check
// refuses an expression Kubernetes would reject or that the Console cannot
// preview. Every error wraps ErrInvalidCron.
func ParseCron(expression string) (CronSchedule, error) {
	var spec CronSchedule
	fields := strings.Fields(strings.TrimSpace(expression))
	if len(fields) != 5 {
		return spec, fmt.Errorf("%w: cron must have five fields", ErrInvalidCron)
	}
	if strings.ContainsAny(expression, "\t\n\r") {
		return spec, fmt.Errorf("%w: cron must be a single line", ErrInvalidCron)
	}
	stars := [5]bool{}
	for index, field := range fields {
		bits, star, err := parseCronField(field, cronBounds[index])
		if err != nil {
			return spec, fmt.Errorf("%w in the %s field", err, cronFieldNames[index])
		}
		spec.bits[index], stars[index] = bits, star
	}
	spec.dayStar, spec.weekdayStar = stars[fieldDay], stars[fieldWeekday]
	return spec, nil
}

// parseCronField checks one comma-separated field. The field is a star when
// one of its terms is a star.
func parseCronField(field string, bounds [2]int) (uint64, bool, error) {
	if field == "" {
		return 0, false, fmt.Errorf("%w: empty cron field", ErrInvalidCron)
	}
	var bits uint64
	star := false
	for term := range strings.SplitSeq(field, ",") {
		termBits, termStar, err := parseCronTerm(term, bounds)
		if err != nil {
			return 0, false, err
		}
		bits |= termBits
		star = star || termStar
	}
	return bits, star, nil
}

// parseCronTerm checks one term: a value, a range or '*', with an optional step.
// A single value with a step, 'a/n', runs from a to the field maximum.
func parseCronTerm(term string, bounds [2]int) (uint64, bool, error) {
	step, stepped := 1, false
	if slash := strings.IndexByte(term, '/'); slash >= 0 {
		value, err := strconv.Atoi(term[slash+1:])
		if err != nil || value < 1 || value > bounds[1]-bounds[0]+1 {
			return 0, false, fmt.Errorf("%w: invalid cron step", ErrInvalidCron)
		}
		step, stepped, term = value, true, term[:slash]
	}
	start, end, star, err := cronSpan(term, bounds, stepped)
	if err != nil {
		return 0, false, err
	}
	var bits uint64
	for value := start; value <= end; value += step {
		bits |= 1 << uint(value)
	}
	return bits, star && step == 1, nil
}

// cronSpan returns the first and the last value of a term without its step.
func cronSpan(term string, bounds [2]int, stepped bool) (int, int, bool, error) {
	switch {
	case term == "*" || term == "?":
		return bounds[0], bounds[1], true, nil
	case strings.Contains(term, "-"):
		start, end, err := parseCronRange(term, bounds)
		return start, end, false, err
	}
	value, err := strconv.Atoi(term)
	if err != nil || !inBounds(value, bounds) {
		return 0, 0, false, fmt.Errorf("%w: invalid cron value", ErrInvalidCron)
	}
	if stepped {
		return value, bounds[1], false, nil
	}
	return value, value, false, nil
}

// parseCronRange checks one 'a-b' range.
func parseCronRange(term string, bounds [2]int) (int, int, error) {
	parts := strings.SplitN(term, "-", 2)
	start, startErr := strconv.Atoi(parts[0])
	end, endErr := strconv.Atoi(parts[1])
	if startErr != nil || endErr != nil || !inBounds(start, bounds) || !inBounds(end, bounds) || start > end {
		return 0, 0, fmt.Errorf("%w: invalid cron range", ErrInvalidCron)
	}
	return start, end, nil
}

func inBounds(value int, bounds [2]int) bool { return value >= bounds[0] && value <= bounds[1] }
