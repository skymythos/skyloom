package personalmemory

import (
	"context"
	"encoding/json"
)

func (r *StoreRepository) GetSettings(ctx context.Context, user string) (Settings, error) {
	var value Settings
	revision, err := r.record(ctx, user, "settings", "settings", &value)
	value.UserID, value.Revision = user, revision
	return value, err
}

func (r *StoreRepository) SaveSettings(ctx context.Context, value Settings, expected uint64) (Settings, error) {
	revision, err := r.saveRecord(ctx, value.UserID, "settings", "settings", value, expected)
	value.Revision = revision
	return value, err
}

func (r *StoreRepository) ListProfiles(ctx context.Context, user string) ([]AgentProfile, error) {
	rows, err := r.records.ListProjectMemories(ctx, memoryRecordScope(user, "profiles"), true)
	values := []AgentProfile{}
	for _, row := range rows {
		var value AgentProfile
		if e := json.Unmarshal([]byte(row.Content), &value); e != nil {
			return nil, e
		}
		value.UserID, value.Revision = user, row.Revision
		values = append(values, value)
	}
	return values, err
}

func (r *StoreRepository) GetProfile(ctx context.Context, user, id string) (AgentProfile, error) {
	var value AgentProfile
	revision, err := r.record(ctx, user, "profiles", id, &value)
	value.UserID, value.Revision = user, revision
	return value, err
}

func (r *StoreRepository) SaveProfile(ctx context.Context, value AgentProfile, expected uint64) (AgentProfile, error) {
	revision, err := r.saveRecord(ctx, value.UserID, "profiles", value.ID, value, expected)
	value.Revision = revision
	return value, err
}

func (r *StoreRepository) CreateSnapshot(ctx context.Context, value Snapshot) error {
	_, err := r.saveRecord(ctx, value.UserID, "inputs", value.ID, value, 0)
	return err
}

func (r *StoreRepository) GetSnapshot(ctx context.Context, user, id string) (Snapshot, error) {
	var value Snapshot
	_, err := r.record(ctx, user, "inputs", id, &value)
	value.UserID = user
	return value, err
}

func (r *StoreRepository) SaveRecallEvent(ctx context.Context, value RecallEvent) error {
	_, err := r.saveRecord(ctx, value.UserID, "recalls", value.ID, value, 0)
	return err
}

func (r *StoreRepository) GetRecallEvent(ctx context.Context, user, id string) (RecallEvent, error) {
	var value RecallEvent
	_, err := r.record(ctx, user, "recalls", id, &value)
	value.UserID = user
	return value, err
}

func (r *StoreRepository) ListRecallEvents(ctx context.Context, user string, limit uint) ([]RecallEvent, error) {
	values, _, err := r.ListRecallEventsPage(ctx, user, 0, limit)
	return values, err
}

func (r *StoreRepository) ListRecallEventsPage(ctx context.Context, user string, offset, limit uint) ([]RecallEvent, int, error) {
	rows, total, err := r.records.ListRecordsPage(ctx, memoryRecordScope(user, "recalls"), offset, limit)
	if err != nil {
		return nil, 0, err
	}
	values := []RecallEvent{}
	for _, row := range rows {
		var value RecallEvent
		if err = json.Unmarshal([]byte(row.Content), &value); err != nil {
			return nil, 0, err
		}
		value.UserID = user
		values = append(values, value)
	}
	return values, total, nil
}
