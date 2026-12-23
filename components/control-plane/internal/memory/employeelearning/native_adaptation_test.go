package employeelearning

import (
	"context"
	"fmt"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

type manyNativeDrafts struct{}

func (manyNativeDrafts) Distill(context.Context, personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error) {
	drafts := make([]personalmemory.CandidateDraft, 40)
	for i := range drafts {
		drafts[i] = personalmemory.CandidateDraft{Title: fmt.Sprintf("检查项 %d", i), Content: fmt.Sprintf("交付前核对检查项 %d 并保留结果。", i)}
	}
	return drafts, nil
}

func TestNativeExtractionDoesNotRejectMoreThanSixteenFacts(t *testing.T) {
	f := newLearningFixture(t)
	f.s.cfg.Distiller = memorytest.NativeDistiller(f.store, manyNativeDrafts{})
	evidence := f.evidence(t, "many-facts", "work-many", true)
	if err := f.s.Distill(t.Context(), f.p, "root", evidence); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root", Size: 100})
	if err != nil || len(page.Items) != 40 || page.NextCursor != "" {
		t.Fatalf("incomplete extraction: %+v %v", page, err)
	}
}

func TestRecallRanksHighScoreGlobalAndWorkspaceAboveLowScoreProjectFlood(t *testing.T) {
	f := newLearningFixture(t)
	for i := range 24 {
		scope := experienceScope(f.p.SubjectID, "root", employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"})
		stored := StoredExperience{
			Experience: employee.Experience{
				EmployeeID:  "root",
				WorkspaceID: "ws-one",
				ProjectID:   "project-one",
				Kind:        "instruction",
				State:       "active",
				Title:       fmt.Sprintf("项目低分项-%02d", i),
				Content:     fmt.Sprintf("项目琐碎约定-%02d 涉及环境检查", i),
			},
		}
		if _, err := f.store.Upsert(t.Context(), store.UpsertCommand{
			Scope: scope,
			Document: store.Document{
				Level:        store.LevelTopic,
				VirtualPath:  fmt.Sprintf("topics/proj-%02d.md", i),
				Title:        stored.Experience.Title,
				Type:         store.TypeInstruction,
				Status:       store.StatusActive,
				Enabled:      true,
				BodyMarkdown: stored.Experience.Content,
				Metadata:     map[string]any{"employee": stored, "enabled": true},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	globalScope := experienceScope(f.p.SubjectID, "root", employee.ExecutionScope{})
	globalStored := StoredExperience{
		Experience: employee.Experience{
			EmployeeID: "root",
			Kind:       "instruction",
			State:      "active",
			Title:      "全局核心禁令",
			Content:    "禁令迁移：严禁在未核验环境执行破坏性迁移，违反迁移禁令立即中止。",
		},
	}
	if _, err := f.store.Upsert(t.Context(), store.UpsertCommand{
		Scope: globalScope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "topics/global-ban.md",
			Title:        globalStored.Experience.Title,
			Type:         store.TypeInstruction,
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: globalStored.Experience.Content,
			Metadata:     map[string]any{"employee": globalStored, "enabled": true},
		},
	}); err != nil {
		t.Fatal(err)
	}

	recalled, err := f.s.Recall(t.Context(), f.p, employee.ExperienceQuery{
		EmployeeID:     "root",
		ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"},
	}, "迁移禁令 环境")
	if err != nil {
		t.Fatalf("Recall error: %v", err)
	}
	if len(recalled) != 24 || recalled[0].Title != "全局核心禁令" {
		t.Fatalf("expected high-score global experience first despite 24 project entries, got count=%d first=%+v", len(recalled), recalled[0])
	}
}
