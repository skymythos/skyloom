package observabilityrun

import "context"

// ObserveExecution 刷新执行索引的生命周期；恢复后的代次不能沿用上一代的终态或完整性。
func (s *Service) ObserveExecution(ctx context.Context, workspace, execution, status string, generation uint64) error {
	run, err := s.repository.GetByTask(ctx, execution)
	if err != nil {
		return err
	}
	if run.WorkspaceID != workspace {
		return ErrRunNotFound
	}
	generation = max(generation, 1)
	if generation < run.ExecutionGeneration {
		return nil
	}
	if generation == run.ExecutionGeneration && run.Status == status {
		return nil
	}
	run.ExecutionGeneration = generation
	run.Status = status
	run.EndedAt = nil
	if status == "completed" || status == "failed" || status == "canceled" {
		at := s.now().UTC()
		run.EndedAt = &at
	}
	_, err = s.repository.Upsert(ctx, run)
	return err
}

func preserveExecutionLifecycle(current, incoming Run) Run {
	if current.ExecutionGeneration > incoming.ExecutionGeneration {
		incoming.ExecutionGeneration, incoming.Status, incoming.EndedAt = current.ExecutionGeneration, current.Status, current.EndedAt
	}
	return incoming
}
