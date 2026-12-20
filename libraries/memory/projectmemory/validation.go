package projectmemory

import "strings"

const maxBodyBytes = 64 << 10

func validScope(scope Scope) bool {
	return scope.AgentID == "" && scope.AudienceID == "" && scope.Kind == "" && validPart(scope.UserID) && validPart(scope.WorkspaceID) && validPart(scope.ProjectID)
}
func validPart(value string) bool {
	return value != "" && value != "." && value != ".." && len(value) <= 200 && !strings.ContainsAny(value, "/\\\x00\r\n")
}
func validCommand(command Command) bool {
	if !validScope(command.Scope) || !validPart(command.IdempotencyKey) || command.Memory.ProjectID != command.Scope.ProjectID || !validPart(command.Memory.ID) {
		return false
	}
	if command.Operation == "project.memory.delete" {
		return command.ExpectedRevision != 0
	}
	return command.Operation == "project.memory.upsert" && strings.TrimSpace(command.Memory.Title) != "" && len([]rune(strings.TrimSpace(command.Memory.Title))) <= 200 && strings.TrimSpace(command.Memory.Content) != "" && len(command.Memory.Content) <= maxBodyBytes
}
