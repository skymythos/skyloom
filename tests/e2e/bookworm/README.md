# Bookworm local E2E

This fixture exercises the complete local data path with a small, low-cost
application:

```text
requirements -> frontend --\
               backend  ----> review
```

- GitLab CE runs locally at `https://host.docker.internal:8443` with a
  throw-away CA trusted only by the derived local Fusion image.
- All WorkNodes use the `codex` ACP runtime and DeepSeek `deepseek-v4-flash` over
  the native OpenAI Responses protocol.
- `frontend` and `backend` use disjoint directories and explicitly promote
  their worktree changes. `review` waits for both, consumes both immutable
  reports, and validates the merged workspace.
- The requirements prompt deliberately opens a short intervention window so
  the Console can verify Stop, queued Prompt, force-intervene, and BTW without
  making the implementation WorkNodes artificially expensive.

Secrets, generated certificates, GitLab data, cookies, and test evidence stay
outside the repository under `/private/tmp/fusion-bookworm-e2e` or Docker named
volumes.
