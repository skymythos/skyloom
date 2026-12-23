# Harness OpenAPI

> Use a workspace key to start managed agent sessions, trigger automations, and search published knowledge.

> Official URL: https://skymythos.ai/docs/openapi/

<a href="/openapi/harness.yaml" download="harness.yaml">Download the Harness OpenAPI 3.1 YAML</a> to import 15 native operations into your API client. The file covers workspace key access and the main response fields. Replace the example server with your Harness instance and check the API version against your deployment. The seven [compatibility operations](#compatibility) are documented separately below.

## Server and permissions

Ask a workspace administrator to select scopes and target resources under **Team → [OpenAPI Keys](en/features/openapi-keys.md)**. For example, to inspect one agent’s sessions, grant `autopilot:sessions:read` for that agent ID. To start sessions as well, grant `autopilot:sessions:invoke` for the same agent.

Set `HARNESS_URL` on the server to your instance URL, such as `https://harness.example.com`, without a trailing slash or `/api/v1`. Inject `HARNESS_KEY` from a secret manager. Send `Authorization: Bearer <key>` and keep the key out of browser code, URLs and logs. For direct model calls, use the [Lyra gateway and its own credentials](https://skymythos.ai/docs/lyra/openapi).

## Create and read a session

[Publish a managed agent](en/features/autopilot-suite/autopilot.md) and configure OpenAPI access. Set `AGENT_SLUG` to its slug for `POST /api/v1/autopilot/agents/{slug}/sessions`. This example starts a session for ticket 4821 and uses `jq` to capture the session ID. Starting a session may incur model charges.

```bash
SESSION_ID=$(curl -sS --fail-with-body \
  "$HARNESS_URL/api/v1/autopilot/agents/$AGENT_SLUG/sessions" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "callerId": "portal-user-73",
    "initialMessage": "Summarize ticket 4821: export times out.",
    "idempotencyKey": "ticket-4821-start"
  }' | jq -er '.data.id // empty')

curl -sS --fail-with-body \
  "$HARNESS_URL/api/v1/autopilot/sessions/${SESSION_ID:?}" \
  -H "Authorization: Bearer $HARNESS_KEY"
```

A successful create returns HTTP `201` with the session ID in `data.id`. The detail request returns HTTP `200` with progress in `data.session.status` and history in `data.events`. The key supplies the workspace by default. Any explicit `workspaceId` must match the key’s workspace.

- Set `callerId` at creation to a user identifier verified by your backend. Store the user-to-session mapping and check ownership before each read or follow-up. The key grants access at the agent level.
- If the create response is lost, retry with the same key and request body. Use a distinct `idempotencyKey` of up to 200 characters for each new session, even when the `callerId` changes.

### Follow-ups, approvals and streaming

The paths below are relative to `/api/v1/autopilot`. Reads use `autopilot:sessions:read`. Posting events uses `autopilot:sessions:invoke`.

| Operation | Usage |
| --- | --- |
| `GET /sessions` | List authorized sessions, optionally filtered by `agentId`. |
| `GET /sessions/{sessionId}` | Read the session and history. Check `pendingApproval` and `waitRevision`. |
| `GET /sessions/{sessionId}/stream` | Subscribe to SSE. The initial `snapshot` has ID `0`. On reconnect, pass the last processed event sequence in `Last-Event-ID`. |
| `POST /sessions/{sessionId}/events` | Send one JSON event. The response contains the updated session in `data`. |

When the [session state](en/features/autopilot-suite/managed-sessions.md) is `idle_warm` or `idle_cold`, send the next message to the same session.

```bash
curl -sS --fail-with-body \
  "$HARNESS_URL/api/v1/autopilot/sessions/${SESSION_ID:?}/events" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -d '{"type":"user.message","text":"Draft a reply to the customer."}'
```

For `waiting_approval`, read `approvalId`, `toolName` and optional `argumentsJson` from `data.session.pendingApproval`. Show the tool and arguments to the reviewer. Send the decision as `type: "tool.approval"` with the current `approvalId`, a boolean `approved`, and `expectedWaitRevision` set to the value of `data.session.waitRevision` at review time.

To end a session, send `type: "session.terminate"` with an optional `reason`. If an event request times out, check the history before resending it.

## Compatibility APIs

These session adapters support existing clients. Creation and follow-ups use the invoke scope. Lookups and subscriptions use the read scope. Both adapters return HTTP `201` with a top-level `id` on creation. Use the [native API](#sessions) for `callerId` or tool approvals.

The **OpenAI-style** session base path is `/api/autopilot/compat/openai/v1/agents/sessions`.

- Send a `POST` to the base path with `agent_id` and optional `input`.
- Append `/{sessionId}` to the base path. Use `GET` to check status or `POST` with `{"input":"Continue","stream":true}` to receive SSE.

The **Anthropic-style** session base path is `/api/autopilot/compat/anthropic/v1/sessions`. You can also authenticate with `x-api-key` alone.

- Send a `POST` to the base path with `agent` and optional `initial_message`. Use `GET /{sessionId}` for details.
- Send `{"events":[{"type":"user.message","content":[{"type":"text","text":"Continue"}]}]}` to `POST /{sessionId}/events`. Subscribe with `GET /{sessionId}/events/stream`.

## Trigger an automation and check results

Grant `automation:runs:create` for a [published, unpaused flow](en/features/autopilot-suite/automations.md). Replace the workspace and flow IDs below. Supply any required flow parameters in `inputs`. Set `revision` to select a published revision or omit it to use the latest one.

```bash
curl -sS --fail-with-body "$HARNESS_URL/api/v1/agent-flows/run-create" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: ticket-4821-review" \
  -d '{"workspaceId":"ws-1","definitionId":"flow-1","inputs":{}}'
```

HTTP `202` means the service accepted the request. In this sample receipt, the scheduler has yet to assign a run ID.

```json
{
  "code": "ok",
  "info": "",
  "data": {
    "requestId": "ticket-4821-review",
    "workspaceId": "ws-1",
    "definitionId": "flow-1",
    "revision": 1,
    "trigger": "api",
    "status": "accepted",
    "reason": "",
    "runId": "",
    "receiptUrl": "/api/v1/agent-flows/run-receipt?workspaceId=ws-1&requestId=ticket-4821-review"
  }
}
```

1. Use the same key to `GET` the relative path in `data.receiptUrl` on your instance. You can also call `GET /api/v1/agent-flows/run-receipt` with `workspaceId` and `requestId`. Check `status` and `reason` if the service rejected or skipped the request.
2. Once `runId` has a value, use `automation:runs:read` to call `GET /api/v1/cowork/run-get` with `workspaceId` and `runId` for the run status and node outputs.
3. To list runs, call `GET /api/v1/cowork/run-list` with `workspaceId`. Filter by `definitionId` and `status` as needed. Pass the previous page’s `nextCursor` as `before`.

Flow triggers require the `Idempotency-Key` header. Use 1 to 200 ASCII characters. If the response is lost, retry with the same workspace key, idempotency key and inputs. A replayed receipt includes `Idempotency-Replayed: true`.

## Search and sync knowledge

With `knowledge:bases:search`, call `GET /api/v1/knowledge-base/list-workspace?workspaceId=ws-1` to list authorized bases. This example searches published knowledge in the workspace’s own authorized bases. Add `knowledgeBaseId` to narrow the search to one base.

```bash
curl -sS --fail-with-body "$HARNESS_URL/api/v1/knowledge-base/search" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -d '{"query":"export timeout","page":1,"size":5}'
```

Matches appear in the `data` array. To read documents, grant `knowledge:documents:read` for the target base. Personal bases, bases shared from other workspaces and unpublished drafts are outside the key’s reach.

| Operation | Query parameters and result |
| --- | --- |
| `GET /api/v1/knowledge-document/list` | Supply `knowledgeBaseId`. Paginate with `page` and `size`. |
| `GET /api/v1/knowledge-document/get` | Supply `knowledgeBaseId` and `documentId` to read published details. Text is in `data.content`. |
| `GET /api/v1/knowledge-document/content` | Use the same parameters for a non-text file. Honor the returned `Content-Type`. Text files return `404`. An optional `revisionId` must match the current published revision. |

<Enterprise /> To push external documents, configure an API task in [knowledge sync](en/features/knowledge-suite/knowledge-sync.md) and grant `knowledge:sync:import` for the **task ID**. Call `POST /api/v1/knowledge-sync/import` with an `Idempotency-Key` header of 1 to 128 characters. The JSON body requires `workspaceId`, `taskId`, `externalDocumentId`, `title` and `content`. Optional `contentType` values are `text/markdown` and `text/plain`. Inspect `data.status` and `data.items` for the import outcome.

## Troubleshoot requests

Native JSON responses contain `code`, `info` and `data`. Check the HTTP status first, then the application error code.

| HTTP status | What to check |
| --- | --- |
| `400` | Verify the path, required fields and input types. For `agent_flows.invalid_inputs`, check `data.errors` or `data.details.errors` when a trace ID is present. |
| `401` | Check the Bearer format, expiration and revocation. An invalid Authorization header prevents fallback to a browser session. |
| `403` | Check endpoint availability, scope, target resource and workspace. For `openapikey.owner_inactive`, ask an administrator to rebind the owner. |
| `404` | Check that the agent is published, the session or receipt ID is correct, and the requested document revision is published. |
| `409` | Check for conflicting inputs under the same key, a paused flow, or a stale approval revision. After an approval conflict, reload the session and review the pending action before deciding whether to resubmit. |

For an end-to-end example, see [integrating managed agents](en/practice-cases/practice-managed-agents-openapi.md).
