package agentsservice

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestRunAdmissionFreezesReusableConnectionAndHidesItsDestination(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
	actor := principal(iam.WorkspaceMember)
	def, err := q.Store.GetDefinition(t.Context(), "w", "first")
	if err != nil {
		t.Fatal(err)
	}
	def.Notifications = []automation.Notification{binding.Notification}
	def, err = q.Service.Save(t.Context(), actor, def, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Service.Publish(t.Context(), actor, "w", "first", def.Revision); err != nil {
		t.Fatal(err)
	}
	first, err := q.Service.invokeDirect(t.Context(), actor, "w", "first", 2, map[string]any{"value": "a"}, "first-notification", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := q.Connections.Resolve(t.Context(), actor, "w", binding.ConnectionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.URL = "https://hooks.example/second"
	if _, err = q.Connections.Save(t.Context(), principal(iam.WorkspaceAdmin), notifications.SaveRequest{Connection: c, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	second, err := q.Service.invokeDirect(t.Context(), actor, "w", "first", 2, map[string]any{"value": "a"}, "second-notification", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Notifications) != 1 || first.Notifications[0].ConnectionRevision != 1 || second.Notifications[0].ConnectionRevision != 2 {
		t.Fatal(first.Notifications, second.Notifications)
	}
	raw, _ := json.Marshal(first)
	if strings.Contains(string(raw), "hooks.example") || strings.Contains(string(raw), strings.Repeat("s", 32)) {
		t.Fatal(string(raw))
	}
}

func TestNotificationAdmissionRejectsInvalidAndUnauthorizedRules(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
	def := definition()
	actor := principal(iam.WorkspaceMember)
	cases := [][]automation.Notification{
		{{ConnectionID: "", Events: []string{"succeeded"}}},
		{{ConnectionID: binding.ConnectionID}},
		{{ConnectionID: binding.ConnectionID, Events: []string{"unknown"}}},
		{{ConnectionID: binding.ConnectionID, Events: []string{"failed", "failed"}}},
		{binding.Notification, binding.Notification},
	}
	tooMany := make([]automation.Notification, 21)
	cases = append(cases, tooMany)
	for _, rules := range cases {
		def.Notifications = rules
		if _, err := q.Service.notificationSnapshots(t.Context(), actor, def); !errors.Is(err, ErrInvalid) {
			t.Fatal(rules, err)
		}
	}
	for _, rule := range []automation.Notification{
		{ConnectionID: binding.ConnectionID, Events: []string{"succeeded"}, Export: map[string]string{"leak": "sensitive"}},
		{ConnectionID: "not-found", Events: []string{"failed"}},
	} {
		def.Notifications = []automation.Notification{rule}
		if _, err := q.Service.notificationSnapshots(t.Context(), actor, def); !errors.Is(err, ErrForbidden) {
			t.Fatal(rule, err)
		}
	}
	def.Notifications = []automation.Notification{binding.Notification}
	q.Service.Notifications = nil
	if _, err := q.Service.notificationSnapshots(t.Context(), actor, def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	q.Service.Notifications = &notifications.Service{}
	if _, err := q.Service.notificationSnapshots(t.Context(), actor, def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
