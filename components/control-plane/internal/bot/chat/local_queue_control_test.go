package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
	"time"
)

func TestLocalQueueResumeRefreshesPrivateRunAndRepauseOnFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "resume", true: "renew-fails"}[fail], func(t *testing.T) {
			pg, _, ws, user := newPostgresFixture(t, "composer-restart")
			operations := []string{}
			prepared := 0
			c := workspaceagent.Conversation{ID: "local", WorkspaceID: ws, UserID: user, Type: workspaceagent.ConversationTypeAgentSession}
			detail := workspaceagent.ConversationDetail{Conversation: c, Turns: []workspaceagent.Turn{{ID: "queued", ConversationID: "local", MessageID: "message", Status: workspaceagent.TurnQueued}}, Messages: []workspaceagent.Message{{ID: "message", Role: "user", Text: "frozen"}}}
			r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Prepare: func(_ context.Context, q workspaceagent.AcceptRequest) (native.RunRequest, error) {
				prepared++
				if fail {
					return native.RunRequest{}, workspaceagent.ErrCapabilityUnavailable
				}
				return native.RunRequest{Prompt: q.Message.Text}, nil
			}, Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
				if owner != user {
					t.Fatal("wrong owner")
				}
				operations = append(operations, q.Operation)
				var value any
				switch q.Operation {
				case "locate":
					value = c
				case "queue.control":
					value = api.QueueState{Revision: 2}
				case "get":
					value = detail
				case "start":
					if q.Native.Prompt != "frozen" || q.TurnID != "queued" {
						t.Fatal("restarted message changed")
					}
					value = map[string]bool{"accepted": true}
				}
				body, _ := json.Marshal(value)
				return api.Response{Data: body}, nil
			})})
			_, err := r.ControlQueue(t.Context(), user, ws, "local", api.QueueControl{Action: "resume", ExpectedQueueRevision: 1}, time.Now())
			if prepared != 1 {
				t.Fatal("resume did not renew credentials")
			}
			if fail && !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
				t.Fatal(err)
			}
			if !fail && err != nil {
				t.Fatal(err)
			}
			if fail && operations[len(operations)-1] != "queue.control" {
				t.Fatal("failed renewal left queue runnable")
			}
		})
	}
}
