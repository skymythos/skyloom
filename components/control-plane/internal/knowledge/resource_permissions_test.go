package knowledge_test

import (
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"testing"
)

func TestKnowledgeEditingAndDeletionPermissions(t *testing.T) {
	for _, test := range []struct {
		name         string
		principal    knowledge.Principal
		scope        knowledge.KnowledgeScope
		edit, delete bool
	}{
		{"shared member", knowledge.Principal{SubjectID: "other", WorkspaceIDs: []string{"team"}}, knowledge.KnowledgeScopeWorkspace, true, false},
		{"author member", knowledge.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}, knowledge.KnowledgeScopeWorkspace, true, true},
		{"admin", knowledge.Principal{SubjectID: "admin", WorkspaceAdminIDs: []string{"team"}}, knowledge.KnowledgeScopeWorkspace, true, true},
		{"viewer author", knowledge.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}, WorkspaceViewerIDs: []string{"team"}}, knowledge.KnowledgeScopeWorkspace, false, false},
		{"foreign author", knowledge.Principal{SubjectID: "author", WorkspaceIDs: []string{"other"}}, knowledge.KnowledgeScopeWorkspace, false, false},
		{"platform admin", knowledge.Principal{SubjectID: "admin", SystemAdmin: true}, knowledge.KnowledgeScopeWorkspace, true, true},
		{"operations", knowledge.Principal{SubjectID: "operations", PlatformOperator: true}, knowledge.KnowledgeScopeWorkspace, false, false},
		{"personal owner", knowledge.Principal{SubjectID: "author"}, knowledge.KnowledgeScopeSelf, true, true},
		{"personal other", knowledge.Principal{SubjectID: "other", WorkspaceAdminIDs: []string{"team"}}, knowledge.KnowledgeScopeSelf, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := knowledge.KnowledgeBase{Scope: test.scope, OwnerWorkspaceID: "team", OwnerSubjectID: "author", CreatedBy: "author"}
			if got := test.principal.CanManageKnowledgeBase(base); got != test.edit {
				t.Fatalf("edit=%v, want %v", got, test.edit)
			}
			if got := test.principal.CanDeleteKnowledgeBase(base); got != test.delete {
				t.Fatalf("delete=%v, want %v", got, test.delete)
			}
		})
	}
}
