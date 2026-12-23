package automation

import (
	"errors"
	"testing"
)

func TestParseCronRefusesWhatKubernetesWouldRejectOrWeCannotPredict(t *testing.T) {
	for _, expression := range []string{
		"", "* * * *", "* * * * * *", "@daily", "@every 5m",
		"0 9 * * MON", "0 9 * JAN *", "60 * * * *", "* 24 * * *",
		"0 0 0 * *", "0 0 * 13 *", "* * * * 7", "0 9 * * 1-0",
		"*/0 * * * *", "0-/2 * * * *", "a * * * *", "0 9 * * L", "0 9 1W * *",
	} {
		if _, err := ParseCron(expression); !errors.Is(err, ErrInvalidCron) {
			t.Fatalf("%q was accepted", expression)
		}
	}
	for _, expression := range []string{
		"* * * * *", "0 9 * * 1-5", "*/5 * * * *", "0 0,12 1,15 * *",
		"30 9 * * ?", "0 8-18/2 * * *", "0 0 29 2 *",
	} {
		if _, err := ParseCron(expression); err != nil {
			t.Fatalf("%q was rejected: %v", expression, err)
		}
	}
}
