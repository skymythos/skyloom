package documentsync

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

func seenMembership(rootID, documentID string, candidate ProviderDocument, runID string, now time.Time) SourceMembership {
	return SourceMembership{RootID: rootID, DocumentID: documentID, Path: candidate.Path, ParentExternalID: candidate.ParentExternalID, State: MembershipActive, LastSeenRunID: runID, UpdatedAt: now}
}
func aggregateDocumentState(values []SourceMembership) DocumentState {
	state := DocumentArchived
	for _, value := range values {
		if value.State == MembershipActive {
			return DocumentActive
		}
		if value.State == MembershipQuarantined {
			state = DocumentQuarantined
		}
	}
	return state
}
func replaceMembership(values []SourceMembership, replacement SourceMembership) []SourceMembership {
	for index := range values {
		if values[index].RootID == replacement.RootID {
			values[index] = replacement
			return values
		}
	}
	return append(values, replacement)
}
func failedItem(candidate ProviderDocument, documentID string, err error) SyncItem {
	return SyncItem{ExternalDocumentID: candidate.ExternalID, DocumentID: documentID, Path: candidate.Path, Status: ItemFailed, Error: err.Error(), Err: err}
}
func documentValues(values map[string]SourceDocument) []SourceDocument {
	result := make([]SourceDocument, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}
func membershipValues(values map[string]SourceMembership) []SourceMembership {
	result := make([]SourceMembership, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].DocumentID < result[j].DocumentID })
	return result
}
func sortItems(values []SyncItem) {
	sort.SliceStable(values, func(i, j int) bool {
		if values[i].Path == values[j].Path {
			return values[i].Status < values[j].Status
		}
		return values[i].Path < values[j].Path
	})
}
func documentID(connectionID, projectID, externalID string) string {
	sum := sha256.Sum256([]byte(connectionID + "\x00" + projectID + "\x00" + externalID))
	return "source-document-" + hex.EncodeToString(sum[:12])
}
func importKey(connectionID, projectID, externalID, revision string, body []byte) string {
	hash := sha256.New()
	_, _ = hash.Write([]byte(connectionID + "\x00" + projectID + "\x00" + externalID + "\x00" + revision + "\x00"))
	_, _ = hash.Write(body)
	return "document-import-" + hex.EncodeToString(hash.Sum(nil))
}
func archiveKey(documentID string, revision uint64) string {
	return fmt.Sprintf("document-archive-%s-%d", documentID, revision)
}
func timePointer(value time.Time) *time.Time { value = value.UTC(); return &value }
func randomID(prefix string) string {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return prefix + "-" + strings.ReplaceAll(time.Now().UTC().Format(time.RFC3339Nano), ":", "")
	}
	return prefix + "-" + hex.EncodeToString(bytes[:])
}

func cloneRoot(value SourceRoot) SourceRoot {
	value.Task = cloneTask(value.Task)
	if value.LastSyncAt != nil {
		copy := *value.LastSyncAt
		value.LastSyncAt = &copy
	}
	if value.LastSuccessAt != nil {
		copy := *value.LastSuccessAt
		value.LastSuccessAt = &copy
	}
	return value
}

func cloneRun(value SyncRun) SyncRun {
	value.Items = append([]SyncItem(nil), value.Items...)
	return value
}

func validateCommit(request CommitRequest) error {
	if err := request.Root.Validate(); err != nil {
		return err
	}
	if err := validateCommitRun(request); err != nil {
		return err
	}
	for _, value := range request.Documents {
		if !validCommitDocument(value, request.Root) {
			return ErrInvalid
		}
	}
	for _, value := range request.Memberships {
		if !validCommitMembership(value, request.Root.ID) {
			return ErrInvalid
		}
	}
	for _, item := range request.Run.Items {
		if blank(item.ExternalDocumentID) || !validItemStatus(item.Status) {
			return ErrInvalid
		}
	}
	return nil
}

func validateCommitRun(request CommitRequest) error {
	if !validCommitScope(request) || !validCommitRunTiming(request.Run) {
		return ErrInvalid
	}
	return nil
}

func validCommitScope(request CommitRequest) bool {
	if request.Root.Status == "" || request.Run.ID == "" || request.Run.RootID != request.Root.ID {
		return false
	}
	return !blank(request.Lease.Owner) && !blank(request.Lease.Token) && request.Lease.RootID == request.Root.ID
}

func validCommitRunTiming(run SyncRun) bool {
	if !validRunStatus(run.Status) || run.StartedAt.IsZero() {
		return false
	}
	if run.Status == RunRunning {
		return run.FinishedAt.IsZero()
	}
	return !run.FinishedAt.IsZero() && !run.FinishedAt.Before(run.StartedAt)
}

func validCommitDocument(value SourceDocument, root SourceRoot) bool {
	return !blank(value.ID) && currentDocumentForRoot(value, root) && value.ProjectID == root.ProjectID && value.Provider == root.Provider && !blank(value.ExternalDocumentID) && !blank(value.Name) && validDocumentState(value.State) && !value.UpdatedAt.IsZero()
}

func validCommitMembership(value SourceMembership, rootID string) bool {
	if value.RootID != rootID || blank(value.DocumentID) || !validMembershipState(value.State) || value.UpdatedAt.IsZero() {
		return false
	}
	clean, err := cleanPath(value.Path)
	return err == nil && clean == value.Path
}

func validRunStatus(value RunStatus) bool {
	return value == RunRunning || value == RunSucceeded || value == RunPartial || value == RunFailed || value == RunAuthorizationFailed || value == RunStopped
}

func validDocumentState(value DocumentState) bool {
	return value == DocumentActive || value == DocumentQuarantined || value == DocumentArchived
}

func validMembershipState(value MembershipState) bool {
	return value == MembershipActive || value == MembershipQuarantined || value == MembershipArchived
}

func currentDocumentForRoot(document SourceDocument, root SourceRoot) bool {
	return document.ConnectionID == root.ConnectionID && document.Provider == root.Provider && document.targetScope() == root.TargetScope()
}
