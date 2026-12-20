package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

type postgresCloneCredentialResolver struct{ secret string }

func (r postgresCloneCredentialResolver) ResolveRepositoryCloneCredential(context.Context, string, string, string) (conversationworkspace.RepositoryCloneCredential, error) {
	return conversationworkspace.RepositoryCloneCredential{Username: "oauth2", Token: r.secret}, nil
}

func TestPostgresRepositoryCloneJobsAreDurableIdempotentAndAtomicallyClaimed(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "repository-clone")
	conversationID := "conversation-" + workspaceID
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,title,conversation_type,created_at,updated_at) VALUES($1,$2,$3,'Clone','agent_session',now(),now())`, conversationID, userID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM workspace_chat_conversations WHERE id=$1`, conversationID)
	})
	principal := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	if err := application.SetRepositoryCloneJobs(repository); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: workspaceID, ConversationID: conversationID, URL: "https://github.com/example/one.git", Directory: "one"}, RequestID: "request-one"}
	first, err := application.StartConversationRepositoryClone(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := application.StartConversationRepositoryClone(t.Context(), principal, request)
	if err != nil || replayed.ID != first.ID {
		t.Fatalf("idempotent replay = %#v, %v", replayed, err)
	}
	request.URL = "https://github.com/example/changed.git"
	if _, err = application.StartConversationRepositoryClone(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("changed replay error = %v", err)
	}
	request = workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: workspaceID, ConversationID: conversationID, URL: "https://github.com/example/two.git", Directory: "two"}, RequestID: "request-two"}
	if _, err = application.StartConversationRepositoryClone(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}

	claimed := make(chan workspaceagent.RepositoryCloneRecord, 2)
	errs := make(chan error, 2)
	start := make(chan struct{})
	var group sync.WaitGroup
	for _, owner := range []string{"worker-a", "worker-b"} {
		group.Add(1)
		go func(owner string) {
			defer group.Done()
			<-start
			job, claimErr := repository.ClaimRepositoryClone(t.Context(), owner, time.Minute, time.Now().UTC())
			claimed <- job
			errs <- claimErr
		}(owner)
	}
	close(start)
	group.Wait()
	close(claimed)
	close(errs)
	ids := map[string]bool{}
	for claimErr := range errs {
		if claimErr != nil {
			t.Fatal(claimErr)
		}
	}
	for job := range claimed {
		ids[job.ID] = true
	}
	if len(ids) != 2 {
		t.Fatalf("claims were not exclusive: %#v", ids)
	}
	for id := range ids {
		owner := "worker-a"
		var actualOwner string
		if err = pool.QueryRow(t.Context(), `SELECT lease_owner FROM workspace_agent_repository_clone_jobs WHERE id=$1`, id).Scan(&actualOwner); err != nil {
			t.Fatal(err)
		}
		owner = actualOwner
		if err = repository.CompleteRepositoryClone(t.Context(), id, owner, workspaceagent.RepositoryCloneSucceeded, "repositories/durable", "", time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := application.ListConversationRepositoryClones(t.Context(), principal, workspaceID, conversationID)
	if err != nil || len(listed) != 2 {
		t.Fatalf("persisted list = %#v, %v", listed, err)
	}
	for _, job := range listed {
		if job.State != workspaceagent.RepositoryCloneSucceeded || job.Path != "repositories/durable" {
			t.Fatalf("terminal job = %#v", job)
		}
	}
}

func TestPostgresRepositoryCloneJobNeverPersistsResolvedCredential(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "repository-clone-secret")
	conversationID := "conversation-" + workspaceID
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,title,conversation_type,created_at,updated_at) VALUES($1,$2,$3,'Clone','agent_session',now(),now())`, conversationID, userID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM workspace_chat_conversations WHERE id=$1`, conversationID)
	})
	principal := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetRepositoryCloneJobs(repository)
	credentialSecret := "credential-must-never-be-persisted"
	_ = application.SetRepositoryCloneCredentialResolver(postgresCloneCredentialResolver{secret: credentialSecret})
	job, err := application.StartConversationRepositoryClone(t.Context(), principal, workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: workspaceID, ConversationID: conversationID, URL: "https://github.com/example/private.git", ConnectorID: "github"}, RequestID: "credential-request"})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workspaceagent.NewRepositoryCloneWorker(workspaceagent.RepositoryCloneWorkerConfig{Repository: repository, Application: application, Principals: clonePrincipalResolver{principal}, WorkerID: "credential-worker", Timeout: time.Second, LeaseTTL: 2 * time.Second, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("processed=%v err=%v", processed, processErr)
	}
	if workspace.cloneCredential.Token != credentialSecret {
		t.Fatal("worker did not resolve the personal credential at runtime")
	}
	var persisted string
	if err = pool.QueryRow(t.Context(), `SELECT concat_ws('|',repository_url,branch,directory,connector_id,destination_key,path,error_code,lease_owner) FROM workspace_agent_repository_clone_jobs WHERE id=$1`, job.ID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(persisted, credentialSecret) || strings.Contains(persisted, "oauth2") {
		t.Fatalf("credential persisted: %s", persisted)
	}
	rows, err := pool.Query(t.Context(), `SELECT column_name FROM information_schema.columns WHERE table_name='workspace_agent_repository_clone_jobs' ORDER BY column_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var column string
		if scanErr := rows.Scan(&column); scanErr != nil {
			t.Fatal(scanErr)
		}
		if strings.Contains(column, "token") || strings.Contains(column, "credential") || strings.Contains(column, "username") {
			t.Fatalf("secret-bearing schema column: %s", column)
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}
