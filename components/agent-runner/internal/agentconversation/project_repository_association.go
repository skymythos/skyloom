package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) associateProjectRepository(ctx context.Context, tx *sql.Tx, q api.Request) (api.Project, error) {
	var input api.ProjectRepositoryAssociation
	if json.Unmarshal(q.Value, &input) != nil || !validProjectAssociation(input) {
		return api.Project{}, ErrInvalid
	}
	fingerprint := threadFingerprint(q)
	if response, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint); err != nil {
		return api.Project{}, err
	} else if replay {
		var saved api.Project
		err = json.Unmarshal(response, &saved)
		return saved, err
	}
	project, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, false)
	if err != nil {
		return project, err
	}
	if project.Revision != input.ExpectedRevision {
		return project, ErrConflict
	}
	project.DetachedRepositories = detachedRepositories(project.DetachedRepositories, input.RepositoryPath, input.Associated)
	project.Revision++
	project.UpdatedAt = time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `UPDATE projects SET document=? WHERE id=? AND workspace=?`, encode(project), project.ID, project.WorkspaceID); err != nil {
		return project, err
	}
	if err = saveProjectCommand(ctx, tx, q, fingerprint, project); err != nil {
		return project, err
	}
	return project, tx.Commit()
}

func validProjectAssociation(input api.ProjectRepositoryAssociation) bool {
	return validThreadRepository(input.RepositoryPath) && !strings.HasPrefix(input.RepositoryPath, "repositories/") && input.ExpectedRevision > 0
}

func detachedRepositories(current []string, repository string, associated bool) []string {
	result := slices.Clone(current)
	index := slices.Index(result, repository)
	if associated && index >= 0 {
		result = slices.Delete(result, index, index+1)
	}
	if !associated && index < 0 {
		result = append(result, repository)
	}
	slices.Sort(result)
	return result
}

func associatedThreadRepositories(project api.Project, selected []string) bool {
	for _, repository := range selected {
		if len(project.Repositories) > 0 && !slices.ContainsFunc(project.Repositories, func(binding api.RepositoryBinding) bool { return binding.Directory == repository }) {
			return false
		}
		if slices.Contains(project.DetachedRepositories, repository) {
			return false
		}
	}
	return true
}
