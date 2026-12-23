package developmentenvironment

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
)

func TestPostgresNativeSSHRetirementRemovesSchemaAndPreservesEnvironment(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "fresh"
		if existing {
			name = "existing"
		}
		t.Run(name, func(t *testing.T) {
			dsn := pgtest.Isolated(t)
			pool, _, err := identity.OpenPostgres(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			repository := NewPostgresRepository(pool)
			if err := repository.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			userID := uuid.NewString()
			now := time.Now().UTC()
			if _, err := pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Retirement Test','active','not-used',$3,$3)", userID, userID+"@example.com", now); err != nil {
				t.Fatal(err)
			}
			service := newPersonalService(t, repository, &personalFakeProvider{}, &now)
			environment, err := service.Create(t.Context(), identity.Principal{SubjectID: userID}, CreateRequest{Name: "web-development"})
			if err != nil {
				t.Fatal(err)
			}
			if existing {
				_, err = pool.Exec(t.Context(), `
CREATE TABLE user_development_ssh_public_keys (id text PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, public_key text NOT NULL);
CREATE TABLE ssh_access_targets (name text PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, payload jsonb NOT NULL);
ALTER TABLE user_personal_development_environments ADD COLUMN ssh_public_key_id text NOT NULL DEFAULT 'retired-key', ADD COLUMN ssh_public_key_name text NOT NULL DEFAULT 'Retired Key', ADD COLUMN ssh_public_key_sha256 text NOT NULL DEFAULT 'SHA256:retired';
ALTER TABLE user_personal_development_environments ALTER COLUMN managed_services_json SET DEFAULT '[{"id":"ssh","protocol":"ssh"}]'::jsonb;
UPDATE user_personal_development_environments SET managed_services_json = managed_services_json || '[{"id":"ssh","protocol":"ssh"}]'::jsonb;
`)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(t.Context(), "INSERT INTO user_development_ssh_public_keys VALUES('retired-key',$1,'retired-material');", userID); err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(t.Context(), "INSERT INTO ssh_access_targets VALUES('retired-target',$1,'{}');", userID); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := repository.Migrate(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			var remaining int
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name IN ('user_development_ssh_public_keys','ssh_access_targets')").Scan(&remaining); err != nil || remaining != 0 {
				t.Fatalf("retired tables remain: %d, %v", remaining, err)
			}
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='user_personal_development_environments' AND column_name IN ('ssh_public_key_id','ssh_public_key_name','ssh_public_key_sha256')").Scan(&remaining); err != nil || remaining != 0 {
				t.Fatalf("retired columns remain: %d, %v", remaining, err)
			}
			var defaultValue string
			if err := pool.QueryRow(t.Context(), "SELECT column_default FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='user_personal_development_environments' AND column_name='managed_services_json'").Scan(&defaultValue); err != nil || strings.Contains(defaultValue, "ssh") {
				t.Fatalf("retired service default: %s, %v", defaultValue, err)
			}
			record, err := repository.GetPersonalEnvironment(t.Context(), userID)
			if err != nil || record.ID != environment.ID {
				t.Fatalf("environment lost: %#v, %v", record, err)
			}
			var services []ManagedService
			if err := json.Unmarshal(record.ManagedServicesJSON, &services); err != nil || len(services) != 2 || services[0].ID != "workspace-api" || services[1].ID != "terminal" {
				t.Fatalf("persisted services = %s, %v", record.ManagedServicesJSON, err)
			}
			record.DesiredState = DesiredStopped
			record.UpdatedAt = now.Add(time.Second)
			if _, err := repository.SavePersonalEnvironment(t.Context(), record, record.Revision); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE id=$1", userID).Scan(&remaining); err != nil || remaining != 1 {
				t.Fatalf("user lost: %d, %v", remaining, err)
			}
		})
	}
}
