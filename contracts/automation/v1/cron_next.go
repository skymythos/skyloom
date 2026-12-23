package automation

import "time"

// cronSearchYears limits the search for one activation. An expression such as
// '0 0 30 2 *' never fires; the search stops after this many years.
const cronSearchYears = 5

// Next returns the first activation later than after, in location. The walk
// follows robfig/cron, which the Kubernetes CronJob controller uses, so the
// time is the time at which the CronJob fires: a wall-clock time that a
// daylight-saving change skips does not fire on that day, and a wall-clock
// time that the change repeats fires twice. ok is false when the expression
// does not fire within the search limit.
func (s CronSchedule) Next(after time.Time, location *time.Location) (time.Time, bool) {
	w := cronWalker{spec: s, location: location, t: after.In(location).Truncate(time.Minute).Add(time.Minute)}
	limit := w.t.Year() + cronSearchYears
	for w.t.Year() <= limit {
		if w.month() && w.day() && w.hour() && w.minute() {
			return w.t, true
		}
	}
	return time.Time{}, false
}

func (s CronSchedule) has(field, value int) bool { return s.bits[field]&(1<<uint(value)) != 0 }

// dayMatches applies the robfig/cron rule: when one day field is a star, both
// fields must match; when both are restricted, one of them must match.
func (s CronSchedule) dayMatches(t time.Time) bool {
	day, weekday := s.has(fieldDay, t.Day()), s.has(fieldWeekday, int(t.Weekday()))
	if s.dayStar || s.weekdayStar {
		return day && weekday
	}
	return day || weekday
}

// cronWalker moves a time forward field by field. Each step returns false when it
// passes into the next larger unit; the search then checks all fields again.
type cronWalker struct {
	spec     CronSchedule
	location *time.Location
	t        time.Time
	// moved is true after the first change. The first change also clears the
	// smaller units of the start time.
	moved bool
}

func (w *cronWalker) startAt(t time.Time) {
	if !w.moved {
		w.moved, w.t = true, t
	}
}

func (w *cronWalker) month() bool {
	for !w.spec.has(fieldMonth, int(w.t.Month())) {
		w.startAt(time.Date(w.t.Year(), w.t.Month(), 1, 0, 0, 0, 0, w.location))
		w.t = w.t.AddDate(0, 1, 0)
		if w.t.Month() == time.January {
			return false
		}
	}
	return true
}

func (w *cronWalker) day() bool {
	for !w.spec.dayMatches(w.t) {
		w.startAt(time.Date(w.t.Year(), w.t.Month(), w.t.Day(), 0, 0, 0, 0, w.location))
		w.t = midnight(w.t.AddDate(0, 0, 1))
		if w.t.Day() == 1 {
			return false
		}
	}
	return true
}

// midnight corrects a day start that a daylight-saving change moved off 00:00.
func midnight(t time.Time) time.Time {
	switch hour := t.Hour(); {
	case hour == 0:
		return t
	case hour > 12:
		return t.Add(time.Duration(24-hour) * time.Hour)
	default:
		return t.Add(-time.Duration(hour) * time.Hour)
	}
}

func (w *cronWalker) hour() bool {
	for !w.spec.has(fieldHour, w.t.Hour()) {
		w.startAt(time.Date(w.t.Year(), w.t.Month(), w.t.Day(), w.t.Hour(), 0, 0, 0, w.location))
		w.t = w.t.Add(time.Hour)
		if w.t.Hour() == 0 {
			return false
		}
	}
	return true
}

func (w *cronWalker) minute() bool {
	for !w.spec.has(fieldMinute, w.t.Minute()) {
		w.startAt(w.t.Truncate(time.Minute))
		w.t = w.t.Add(time.Minute)
		if w.t.Minute() == 0 {
			return false
		}
	}
	return true
}
