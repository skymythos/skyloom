# LightRAG local data plane

This is the only local Knowledge data-plane runtime. It is one LightRAG server
per Org; it runs the Fusion fork of the reviewed LightRAG v1.5.6 baseline, not an unmodified upstream
server. LightRAG is not a product entry point.

## Request-scoped namespace boundary

Upstream LightRAG's `WORKSPACE` is process-scoped and cannot isolate a Fusion
request. The Fusion fork adds an internal middleware before every document,
query and graph handler:

1. The only product-facing caller is the Fusion adapter over the ClusterIP
   service. It must send `X-API-Key` and a time-bounded signed assertion with
   `org_id`, canonical namespace, request id and expiry.
2. The fork verifies the assertion using `FUSION_NAMESPACE_ASSERTION_KEY`,
   verifies `org_id` equals the instance Org, and only accepts the canonical
   per-KB namespace `kb_<knowledge-base-id>` bound to its asserted scope. A
   UUID Knowledge Base ID is canonicalized by removing hyphens before signing,
   e.g. `kb_550e8400e29b41d4a716446655440000`.
3. It creates request-local storage contexts from that namespace. It rejects a
   missing, expired, replayed or malformed assertion instead of falling back to
   `WORKSPACE`.

The native WebUI is a separate break-glass path: its `AUTH_ACCOUNTS` session is
an operator identity, not a product user. The fork audits its namespace choice
and cannot use the public control-plane API key to bypass an assertion.

All four LightRAG stores use the shared PostgreSQL cluster through the
dedicated `lightrag` role and `lightrag` schema:

- `PGKVStorage`
- `PGDocStatusStorage`
- `PGVectorStorage`
- `PGTableGraphStorage`

Raw documents belong in the Fusion object-storage contract. The fork reads only
the asserted `org/<org-id>/knowledge/...` object from private MinIO/S3 using a
dedicated read-only runtime credential, verifies SHA-256, and extracts txt,
Markdown, PDF, PNG, JPEG and WebP. Audio/video and caller supplied
`inline_base64` are rejected. It never receives a product-user credential.

## Image and credentials

Set `LIGHTRAG_IMAGE` to an immutable `ghcr.io/skymythos-ai/fusion-lightrag:v1.5.6-namespace.3@sha256:<digest>` reference after verifying the upstream v1.5.6 tag/commit signature and the reviewed Fusion fork provenance. The checked-in example deliberately has no deployable digest. This prevents an accidental mutable-tag rollout. Versions before v1.5.6 are forbidden because of the documented authentication and resource-exhaustion vulnerabilities.

Console exposes one AI Gateway entry, but the runtime keeps two independently
configured OpenAI-compatible backends: `LLM_*` and `VLM_*` use the AI Gateway
`/v1` URL and Bearer credential, while `EMBEDDING_*` uses the separate Embedding
Gateway URL and credential. VLM intentionally does not use provider-native
Gemini authentication, so every request remains inside Fusion's identity and
cost-attribution boundary. Embeddings are permanently `BAAI/bge-m3` at `1024` dimensions
and are served by the standalone embedding runtime; neither endpoint nor key
is silently reused across the two data paths.

## Break-glass operation

The Compose port is bound only to `127.0.0.1`. Kubernetes keeps LightRAG on a
ClusterIP service and publishes the native UI only through the dedicated local
Gateway hostname `lightrag.fusion.localhost`; it is not linked from product
navigation. `WHITELIST_PATHS=/health` leaves every other API call behind an
`X-API-Key` or the independent operator session. Shared and production
environments must additionally restrict the Gateway with TLS and an operator
access policy. Product users, tasks and agents receive neither the native URL
nor a LightRAG API key.

Before starting Compose, bootstrap the role/schema against the shared
PostgreSQL administration container, then run `./validate.sh` and `docker
compose --env-file .env up -d`. Do not add a second PostgreSQL instance, public
ingress, or a direct browser API.
