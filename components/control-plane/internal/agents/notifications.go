package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

func (s *Service) notificationSnapshots(ctx context.Context, p iam.Principal, def automation.Definition) ([]automation.NotificationSnapshot, error) {
	if len(def.Notifications) > 20 {
		return nil, ErrInvalid
	}
	result := make([]automation.NotificationSnapshot, 0, len(def.Notifications))
	seen := map[string]bool{}
	for _, rule := range def.Notifications {
		if !validNotification(rule) || seen[rule.ConnectionID] {
			return nil, ErrInvalid
		}
		seen[rule.ConnectionID] = true
		if s.Notifications == nil {
			return nil, ErrUnavailable
		}
		connection, err := s.Notifications.ResolveExport(ctx, p, def.WorkspaceID, rule.ConnectionID, 0, rule.Export)
		if err != nil {
			return nil, notificationError(err)
		}
		rule.Export, rule.Events = maps.Clone(rule.Export), slices.Clone(rule.Events)
		result = append(result, automation.NotificationSnapshot{Notification: rule, ConnectionRevision: connection.Revision})
	}
	return result, nil
}

func validNotification(rule automation.Notification) bool {
	if rule.ConnectionID == "" || len(rule.Events) == 0 || len(rule.Events) > 3 {
		return false
	}
	seen := map[string]bool{}
	for _, event := range rule.Events {
		if !slices.Contains([]string{"succeeded", "failed", "canceled"}, event) || seen[event] {
			return false
		}
		seen[event] = true
	}
	return true
}

func notificationError(err error) error {
	if errors.Is(err, notificationconnection.ErrAuthorization) {
		return fmt.Errorf("%w: %w", ErrForbidden, err)
	}
	if errors.Is(err, notificationconnection.ErrForbidden) || errors.Is(err, notificationconnection.ErrNotFound) {
		return ErrForbidden
	}
	return ErrUnavailable
}

func (s *Service) authorizeNotifications(ctx context.Context, p iam.Principal, workspace string, snapshots []automation.NotificationSnapshot) error {
	for _, snapshot := range snapshots {
		if s.Notifications == nil {
			return ErrUnavailable
		}
		if err := s.Notifications.CheckAuthorization(ctx, p, workspace, snapshot.ConnectionID, snapshot.ConnectionRevision); err != nil {
			return notificationError(err)
		}
	}
	return nil
}

type notificationEvent struct {
	RunID         string                            `json:"runId"`
	CreatedBy     string                            `json:"createdBy"`
	Status        string                            `json:"status"`
	Notifications []automation.NotificationSnapshot `json:"notifications"`
}

func (q *EventQueue) enqueueNotification(ctx context.Context, tx pgx.Tx, event automation.Event, rule automation.NotificationSnapshot, owner, runID string) error {
	if q.Connections == nil || q.Connections.Store == nil {
		return ErrUnavailable
	}
	connection, err := notificationconnection.ReadVersion(ctx, tx, rule.ConnectionID, rule.ConnectionRevision)
	if err != nil {
		return err
	}
	data, err := eventInputs(event, automation.Subscription{Mapping: rule.Export})
	status, lastError := "pending", ""
	if err != nil {
		status, lastError, data = "dead", "export_field_unavailable", map[string]any{}
	}
	out := event
	out.Data = data
	id := hashValue([]string{event.WorkspaceID, event.Source, event.ID, rule.ConnectionID})
	body, err := notificationconnection.EncodeMessage(connection.Connection, out, id)
	if errors.Is(err, notificationconnection.ErrMessage) {
		status, lastError, out.Data = "dead", "message_template_invalid", map[string]any{}
		body, err = json.Marshal(out)
	}
	if err != nil || len(body) > 256<<10 {
		status, lastError, out.Data = "dead", "payload_too_large", map[string]any{}
		body, err = json.Marshal(out)
		if err != nil {
			return err
		}
	}
	binding, err := json.Marshal(rule)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cowork_event_deliveries(workspace_id,id,sink_id,body,status,binding,created_by,run_id,last_error)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, event.WorkspaceID, id, rule.ConnectionID, body, status, binding, owner, runID, lastError)
	return err
}

func (q *EventQueue) deliverySink(ctx context.Context, workspace, owner string, binding automation.NotificationSnapshot) (EventSink, error) {
	if q.Connections == nil || q.Principal == nil || owner == "" {
		return EventSink{}, ErrUnavailable
	}
	p, err := q.Principal(ctx, owner)
	if err != nil {
		return EventSink{}, err
	}
	c, err := q.Connections.ResolveExport(ctx, p, workspace, binding.ConnectionID, binding.ConnectionRevision, binding.Export)
	if err != nil {
		return EventSink{}, err
	}
	credentials, err := q.Connections.DeliveryCredentials(ctx, p, workspace, c, binding.Export)
	if err != nil {
		return EventSink{}, err
	}
	// 续期可能等待远端，执行者被停用或移出 Workspace 后不继续外发。
	p, err = q.Principal(ctx, owner)
	if err != nil {
		return EventSink{}, err
	}
	if p.SubjectID != owner || !p.CanAccessWorkspace(workspace) {
		return EventSink{}, notificationconnection.ErrForbidden
	}
	return EventSink{ID: c.ID, WorkspaceID: workspace, URL: credentials.URL, Secret: credentials.Secret, AuthType: c.AuthType, HeaderName: c.HeaderName, Username: c.Username, ResponseType: c.ResponseType}, nil
}
