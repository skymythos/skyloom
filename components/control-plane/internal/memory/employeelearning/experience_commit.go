package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type commandIntent struct {
	Fingerprint string    `json:"fingerprint"`
	StartedAt   time.Time `json:"startedAt"`
}

func (s *Service) intent(ctx context.Context, p iam.Principal, emp, action, key string, input any) (commandIntent, error) {
	if key == "" || len(key) > 200 {
		return commandIntent{}, employee.ErrInvalid
	}
	raw, e := json.Marshal(input)
	if e != nil {
		return commandIntent{}, e
	}
	fp := stable(action, string(raw))
	id := stable("experience-command", key)
	for attempt := 0; attempt < 3; attempt++ {
		items, e := s.list(ctx, p, emp, "experience-commands")
		if e != nil {
			return commandIntent{}, e
		}
		for _, v := range items {
			if v.ID != id {
				continue
			}
			var old commandIntent
			if json.Unmarshal([]byte(v.Content), &old) != nil {
				return commandIntent{}, employee.ErrUnavailable
			}
			if old.Fingerprint != fp {
				return commandIntent{}, employee.ErrIdempotencyConflict
			}
			return old, nil
		}
		v := commandIntent{Fingerprint: fp, StartedAt: s.cfg.Now().UTC()}
		if _, e = s.save(ctx, p, emp, "experience-commands", id, "员工经验命令", key, 0, v); e == nil {
			return v, nil
		}
		if !errors.Is(e, employee.ErrRevisionConflict) {
			return commandIntent{}, e
		}
	}
	return commandIntent{}, employee.ErrRevisionConflict
}
func (s *Service) commitExperience(ctx context.Context, p iam.Principal, emp, id, action, key string, input any, expected uint64, executionScope employee.ExecutionScope, mutation func(*StoredExperience, time.Time) error) (employee.Experience, error) {
	intent, e := s.intent(ctx, p, emp, action, key, input)
	if e != nil {
		return employee.Experience{}, e
	}
	id, e = s.experienceID(ctx, p, emp, id, executionScope)
	if e != nil {
		return employee.Experience{}, e
	}
	values, e := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: emp, EntryID: id, ExecutionScope: executionScope}, true)
	if e != nil {
		return employee.Experience{}, e
	}
	var current StoredExperience
	if len(values) > 1 {
		return employee.Experience{}, employee.ErrUnavailable
	}
	if len(values) == 1 {
		current = values[0]
	} else if expected != 0 {
		return employee.Experience{}, employee.ErrNotFound
	}
	receiptKey := stable(action, key)
	if current.Experience.ID != "" && current.LastCommandID == receiptKey {
		if current.LastCommandFingerprint != intent.Fingerprint {
			return employee.Experience{}, employee.ErrIdempotencyConflict
		}
		return current.Experience, nil
	}
	if current.Experience.Revision != expected {
		return employee.Experience{}, employee.ErrRevisionConflict
	}
	next := current
	if e = mutation(&next, intent.StartedAt); e != nil {
		return employee.Experience{}, e
	}
	next.Experience.Revision = expected + 1
	next.Experience.UpdatedAt = intent.StartedAt
	next.LastCommandID = receiptKey
	next.LastCommandFingerprint = intent.Fingerprint
	saved, e := s.save(ctx, p, emp, "experience", id, next.Experience.Title, action+"-"+key, expected, next)
	if e != nil {
		return employee.Experience{}, e
	}
	if err := json.Unmarshal([]byte(saved.Content), &next); err != nil {
		return employee.Experience{}, err
	}
	return next.Experience, nil
}
