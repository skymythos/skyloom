package skybotpersonal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrExecutionFailed = errors.New("personal runner execution failed")

// CheckModel checks the current connection and the model projection for an explicit
// runtime. Submit checks the same binding again while creating the durable job.
func (s *Store) CheckModel(ctx context.Context, owner, usage, runtime, model string) error {
	selection := Inference{Usage: usage, Runtime: runtime, Model: model, Prompt: "model admission"}
	if s == nil || s.pool == nil || owner == "" {
		return ErrUnavailable
	}
	if s.retired {
		return ErrRetired
	}
	if !validInference(selection) {
		return ErrInvalid
	}
	status, err := s.Status(ctx, owner)
	if err != nil {
		return err
	}
	if !status.Online || !status.Connected || status.Pending || !supportsModel(status.Models, selection) {
		return ErrUnavailable
	}
	return nil
}

// Run owns the remote execution until a terminal device receipt. The caller
// chooses a stable key tied to the canonical Chat Turn or Task record.
func (s *Store) Run(ctx context.Context, owner string, input Inference) (string, error) {
	if s == nil || s.pool == nil {
		return "", ErrUnavailable
	}
	if owner == "" || input.WorkspaceID == "" || strings.TrimSpace(input.IdempotencyKey) == "" || len(input.IdempotencyKey) > 200 {
		return "", ErrInvalid
	}
	input.IdempotencyKey = canonicalKeyPrefix + input.IdempotencyKey
	input.canonical = true
	job, err := s.Submit(ctx, owner, input)
	if err != nil {
		return "", err
	}
	return s.waitForRun(ctx, owner, job.ID)
}

func (s *Store) waitForRun(ctx context.Context, owner, id string) (string, error) {
	result, err := s.Wait(ctx, owner, id)
	if err != nil {
		if ctx.Err() != nil {
			s.cancelRun(ctx, owner, id)
		}
		return "", err
	}
	if result.OK && strings.TrimSpace(result.Reply) != "" {
		return result.Reply, nil
	}
	return "", fmt.Errorf("%w: %s", ErrExecutionFailed, result.Error)
}

func (s *Store) cancelRun(ctx context.Context, owner, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = s.Cancel(ctx, owner, id)
}
