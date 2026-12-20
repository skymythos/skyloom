package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func destinationCloneRequest(project, id, machine, destination string) api.Request {
	q := projectCloneRequest(project, id)
	var input cloneInput
	_ = json.Unmarshal(q.Value, &input)
	input.MachineID, input.DestinationKey, input.Path = machine, destination, "repositories/"+destination
	q.Value = encode(input)
	return q
}

func createDestinationClone(t *testing.T, s *Store, project string, legacy bool, state string) api.Request {
	t.Helper()
	q := destinationCloneRequest(project, "destination-source", "machine", "shared")
	if legacy {
		record := legacyCloneRecord(project, "destination-source", state)
		record["MachineID"], record["DestinationKey"] = "machine", "shared"
		legacyCloneCall(t, s, "clone.legacy.import", record)
		return q
	}
	if state == "queued" {
		for _, id := range []string{"slot-one", "slot-two"} {
			if _, err := s.Clone(t.Context(), projectCloneRequest(project, id)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := s.Clone(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	return q
}

func TestProjectCloneRejectsActiveDestinationAcrossLocalAndLegacy(t *testing.T) {
	t.Parallel()
	for _, legacy := range []bool{false, true} {
		for _, state := range []string{"running", "queued"} {
			name := "local/" + state
			if legacy {
				name = "legacy/" + state
			}
			t.Run(name, func(t *testing.T) {
				s := openTest(t)
				p := createProjectFixture(t, s, "destination-conflict")
				q := createDestinationClone(t, s, p.ID, legacy, state)
				if v, err := s.Clone(t.Context(), q); err != nil || decodeCloneResponse(t, v).Fresh {
					t.Fatalf("active destination broke request replay: %v %v", v, err)
				}
				conflict := destinationCloneRequest(p.ID, "different-request", "machine", "shared")
				if _, err := s.Clone(t.Context(), conflict); !errors.Is(err, ErrConflict) {
					t.Fatalf("different request entered an active destination: %v", err)
				}
				for _, allowed := range []api.Request{
					destinationCloneRequest(p.ID, "other-directory", "machine", "other"),
					destinationCloneRequest(p.ID, "other-machine", "other-machine", "shared"),
				} {
					if _, err := s.Clone(t.Context(), allowed); err != nil {
						t.Fatalf("independent destination rejected: %v", err)
					}
				}
				other := createProjectFixture(t, s, "other-destination-project")
				if _, err := s.Clone(t.Context(), destinationCloneRequest(other.ID, "other-project", "machine", "shared")); err != nil {
					t.Fatalf("independent project rejected: %v", err)
				}
			})
		}
	}
}

func TestProjectCloneDestinationCanRetryAfterTerminal(t *testing.T) {
	t.Parallel()
	for _, legacy := range []bool{false, true} {
		for _, terminal := range []string{"succeeded", "failed"} {
			name := "local/" + terminal
			if legacy {
				name = "legacy/" + terminal
			}
			t.Run(name, func(t *testing.T) {
				s := openTest(t)
				p := createProjectFixture(t, s, "destination-terminal")
				q := createDestinationClone(t, s, p.ID, legacy, "running")
				if legacy {
					record := legacyCloneRecord(p.ID, "destination-source", terminal)
					record["MachineID"], record["DestinationKey"] = "machine", "shared"
					legacyCloneCall(t, s, "clone.legacy.import", record)
				} else if _, err := s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "destination-source", Status: terminal}); err != nil {
					t.Fatal(err)
				}
				if v, err := s.Clone(t.Context(), q); err != nil || decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.State != terminal {
					t.Fatalf("terminal request replay changed: %v %v", v, err)
				}
				v, err := s.Clone(t.Context(), destinationCloneRequest(p.ID, "retry", "machine", "shared"))
				if err != nil || !decodeCloneResponse(t, v).Fresh {
					t.Fatalf("terminal destination blocked a new request: %v %v", v, err)
				}
			})
		}
	}
}
