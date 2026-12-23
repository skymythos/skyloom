package agentsservice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

// validateConnectorSubscriptionRepository 将 GitHub 订阅限制在冻结定义绑定的仓库内。
func validateConnectorSubscriptionRepository(def automation.Definition, s automation.Subscription) error {
	connectorID, github := strings.CutPrefix(s.Source, "connector:github:")
	if !github {
		return nil
	}
	if connectorID != "" && s.Subject != "" {
		for _, repository := range def.Repositories {
			name, err := automation.RepositoryName(repository.URL)
			if err == nil && repository.ConnectorID == connectorID && strings.EqualFold(name, s.Subject) {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: GitHub subscription subject must select a bound repository from the same connector", ErrInvalid)
}

// connectorSubscriptionBound 在全局扇出时复核冻结版本，忽略旧的未绑定订阅。
func connectorSubscriptionBound(ctx context.Context, tx pgx.Tx, s automation.Subscription) (bool, error) {
	if !strings.HasPrefix(s.Source, "connector:github:") {
		return true, nil
	}
	revision, err := readJSON[automation.Revision](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, s.WorkspaceID, s.DefinitionID, s.Revision))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return validateConnectorSubscriptionRepository(revision.Definition, s) == nil, nil
}
