package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type formationExecution struct {
	EmployeeID  string `json:"employeeId"`
	FormationID string `json:"formationId"`
}

// 同一组固定方法的主动/自动请求共用首次发布 saga；持久 CAS 阻止并发创建两套资产。
// 等待中的别名仍为 queued，原 saga 的发布租约与重试逻辑负责唯一副作用。
func (s *Service) canonicalFormation(ctx context.Context, p iam.Principal, f Formation, entries []employee.Experience) (Formation, bool, error) {
	if f.Plan == nil || f.Request.RequireConfirmation {
		return f, true, nil
	}
	root, err := s.cfg.Employees.EnsureRoot(ctx, p)
	if err != nil {
		return f, false, err
	}
	keys := []string{}
	for _, x := range entries {
		keys = append(keys, stable(x.EmployeeID, x.ID, x.Content, executableIdentity(x.Executable)))
	}
	sort.Strings(keys)
	raw, _ := json.Marshal(keys)
	id := stable("formation-execution", f.Request.WorkspaceID, f.Request.ProjectID, f.OutputKind, f.Plan.ExistingEmployeeID, string(raw))
	var owner formationExecution
	for attempt := 0; attempt < 3; attempt++ {
		rows, err := s.list(ctx, p, root.EmployeeID, "formation-execution")
		if err != nil {
			return f, false, err
		}
		var revision uint64
		for _, row := range rows {
			if row.ID == id {
				if json.Unmarshal([]byte(row.Content), &owner) != nil {
					return f, false, employee.ErrUnavailable
				}
				revision = row.Revision
				break
			}
		}
		command := id
		if revision != 0 {
			prior, err := s.Formation(ctx, p, owner.EmployeeID, owner.FormationID)
			if err != nil {
				return f, false, err
			}
			if supportedFormationScope(prior.AssetScope) {
				return s.replayFormation(ctx, p, f, prior)
			}
			command = stable(id, f.ID, strconv.FormatUint(revision, 10))
		}
		owner = formationExecution{EmployeeID: f.EmployeeID, FormationID: f.ID}
		_, err = s.save(ctx, p, root.EmployeeID, "formation-execution", id, "培养执行引用", command, revision, owner)
		if err == nil {
			return f, true, nil
		}
		if !errors.Is(err, employee.ErrRevisionConflict) {
			return f, false, err
		}
		owner = formationExecution{}
	}
	return f, false, employee.ErrRevisionConflict
}

func (s *Service) replayFormation(ctx context.Context, p iam.Principal, f, prior Formation) (Formation, bool, error) {
	if prior.ID == f.ID && prior.EmployeeID == f.EmployeeID {
		return f, true, nil
	}
	var err error
	if prior.State == "failed" || prior.State == "partial" {
		prior, err = s.Retry(ctx, p, prior.EmployeeID, prior.ID, "canonical-"+f.ID+"-"+time.Now().UTC().Format(time.RFC3339Nano), prior.Revision)
		if err != nil {
			return f, false, err
		}
	}
	if prior.State == "queued" {
		prior, err = s.Process(ctx, p, prior.EmployeeID, prior.ID)
		if err != nil {
			return f, false, err
		}
	}
	if prior.State == "completed" {
		f.State = "completed"
		f.Stage = prior.Stage
		f.Artifacts = prior.Artifacts
		f.FormedEmployeeID = prior.FormedEmployeeID
		f.EmployeeConfigured = prior.EmployeeConfigured
		f.FailureCode = ""
	} else if prior.State == "needs_validation" {
		return f, false, employee.ErrNotReady
	} else {
		f.State = "queued"
	}
	f.LeaseUntil = nil
	f, err = s.saveFormation(ctx, p, f, "canonical-result-"+f.ID+"-"+time.Now().UTC().Format(time.RFC3339Nano))
	return f, false, err
}
