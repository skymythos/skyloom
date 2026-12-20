package agentsservice

import (
	"errors"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestValidateConnectorSubscriptionRepository(t *testing.T) {
	def := definition()
	def.Repositories = []automation.Repository{{ConnectorID: "github-com", URL: "https://github.com/acme/widgets.git"}}
	for _, tc := range []struct {
		name, source, subject string
		valid                 bool
	}{
		{"bound", "connector:github:github-com", "Acme/Widgets", true},
		{"arbitrary subject", "connector:github:github-com", "victim/repo", false},
		{"empty subject", "connector:github:github-com", "", false},
		{"other connector", "connector:github:other", "acme/widgets", false},
		{"missing connector", "connector:github:", "acme/widgets", false},
		{"other source", "user:external", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateConnectorSubscriptionRepository(def, automation.Subscription{Source: tc.source, Subject: tc.subject})
			if tc.valid && err != nil || !tc.valid && !errors.Is(err, ErrInvalid) {
				t.Fatalf("validation = %v, valid = %v", err, tc.valid)
			}
		})
	}
}

func TestConnectorSubscriptionBoundUsesFrozenRevision(t *testing.T) {
	q := eventQueueFixture(t)
	def := definition()
	def.ID = "bound"
	def.Repositories = []automation.Repository{{ConnectorID: "github-com", URL: "https://github.com/acme/widgets"}}
	publishDefinition(t, q, def)
	tx, err := q.Store.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	for _, tc := range []struct {
		name string
		sub  automation.Subscription
		want bool
	}{
		{"bound", automation.Subscription{WorkspaceID: "w", DefinitionID: "bound", Revision: 1, Source: "connector:github:github-com", Subject: "acme/widgets"}, true},
		{"unbound subject", automation.Subscription{WorkspaceID: "w", DefinitionID: "bound", Revision: 1, Source: "connector:github:github-com", Subject: "victim/repo"}, false},
		{"legacy revision", automation.Subscription{WorkspaceID: "w", DefinitionID: "first", Revision: 1, Source: "connector:github:github-com", Subject: "acme/widgets"}, false},
		{"missing revision", automation.Subscription{WorkspaceID: "w", DefinitionID: "missing", Revision: 1, Source: "connector:github:github-com", Subject: "acme/widgets"}, false},
		{"other workspace", automation.Subscription{WorkspaceID: "other", DefinitionID: "bound", Revision: 1, Source: "connector:github:github-com", Subject: "acme/widgets"}, false},
		{"other source", automation.Subscription{Source: "user:external"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := connectorSubscriptionBound(t.Context(), tx, tc.sub)
			if err != nil || got != tc.want {
				t.Fatalf("bound = %v, err = %v, want %v", got, err, tc.want)
			}
		})
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err = connectorSubscriptionBound(t.Context(), tx, automation.Subscription{Source: "connector:github:github-com"})
	if err == nil {
		t.Fatal("closed transaction did not report dependency failure")
	}
}
