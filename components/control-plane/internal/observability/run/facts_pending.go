package observabilityrun

import (
	"context"
	"errors"
	"log/slog"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

type factJournal interface {
	AppendFacts(context.Context, string, []observation.Fact) error
	AcknowledgeFacts(context.Context, string, []observation.Fact) error
	PendingFacts(context.Context) ([]Run, error)
}

// RecordFacts 将控制面模型调用先交给已有 Run 的持久记录，再尝试上报；目标故障由后台重传。
func (s *Service) RecordFacts(ctx context.Context, workspace, execution string, facts []observation.Fact) error {
	if len(facts) == 0 || s.Facts == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	run, err := s.repository.GetByTask(ctx, execution)
	if err != nil {
		return err
	}
	if run.WorkspaceID != workspace {
		return ErrRunNotFound
	}
	if err := validatePendingFacts(workspace, execution, facts); err != nil {
		return err
	}
	journal, ok := s.repository.(factJournal)
	if !ok {
		return errors.New("durable observation journal unavailable")
	}
	if err := journal.AppendFacts(ctx, run.RunID, facts); err != nil {
		return err
	}
	if len(run.PendingFacts) > 0 {
		return nil
	}
	flushCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if err := s.flushFactRun(flushCtx, run.RunID); err != nil {
		slog.Warn("execution statistics queued for retry", "execution_id", execution)
	}
	return nil
}

func (s *Service) flushFactRun(ctx context.Context, id string) error {
	run, err := s.repository.Get(ctx, id)
	if err != nil {
		return err
	}
	if len(run.PendingFacts) == 0 {
		return nil
	}
	if err := s.Facts.Write(ctx, run.WorkspaceID, run.TaskID, run.PendingFacts); err != nil {
		return err
	}
	return s.repository.(factJournal).AcknowledgeFacts(ctx, id, run.PendingFacts)
}

// FlushPendingFacts 与现有会话观测协调循环一起运行，控制面重启后仍会重传未确认调用。
func (s *Service) FlushPendingFacts(ctx context.Context) error {
	journal, ok := s.repository.(factJournal)
	if !ok || s.Facts == nil {
		return nil
	}
	runs, err := journal.PendingFacts(ctx)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if err := s.flushFactRun(ctx, run.RunID); err != nil {
			return err
		}
	}
	return nil
}

func validatePendingFacts(workspace, execution string, facts []observation.Fact) error {
	for _, fact := range facts {
		if err := fact.Validate(); err != nil {
			return err
		}
		if fact.WorkspaceID != workspace || fact.ExecutionID != execution {
			return ErrSourceConflict
		}
	}
	return nil
}
