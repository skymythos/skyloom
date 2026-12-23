package taskcontract

import "testing"

func TestListQueryValidatesStatusAndSafeOffset(t *testing.T) {
	for _, status := range []TaskStatus{"", TaskCreating, TaskRunning, TaskPaused, TaskCompleted, TaskFailed, TaskCanceled} {
		if !(ListQuery{WorkspaceID: "workspace", Status: status, Page: 1, Size: 20}).Valid() {
			t.Fatalf("rejected valid status %q", status)
		}
	}
	for _, query := range []ListQuery{
		{Page: 1, Size: 20},
		{WorkspaceID: "workspace", Page: 0, Size: 20},
		{WorkspaceID: "workspace", Page: 1, Size: 0},
		{WorkspaceID: "workspace", Page: 1, Size: 101},
		{WorkspaceID: "workspace", Page: int(^uint(0) >> 1), Size: 100},
		{WorkspaceID: "workspace", Page: 1, Size: 20, Status: "invalid"},
	} {
		if query.Valid() {
			t.Fatalf("accepted invalid query %+v", query)
		}
	}
}
