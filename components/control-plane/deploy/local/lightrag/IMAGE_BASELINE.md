# LightRAG image baseline

- Upstream source tag: `v1.5.6`
- Upstream source commit: `b33c6b0812cddf39206e48a9810112e51f025274`
- Fusion fork revision: `namespace.3`
- Production image form: `ghcr.io/skymythos-ai/fusion-lightrag:v1.5.6-namespace.3@sha256:<64 lowercase hex>`
- Audited OrbStack image form: `localhost:5000/fusion-lightrag:v1.5.6-namespace.3@sha256:<64 lowercase hex>`

The upstream tag is the minimum patched line for GHSA-mmg5-8x8q-v934,
GHSA-2hjx-23vw-wvw4 and GHSA-26pm-px5v-8c4w. The digest is intentionally not checked in until the
Fusion fork is built, tested, signed and its provenance records this exact
upstream commit. Local acceptance may push the same tested image into the
private loopback registry; the current Helm image contract still rejects every other tag,
commit or mutable image reference. Promote a newer upstream version only with a replacement
review, fork revision and immutable digest.

The fork also pins the upstream Dockerfile build inputs: `oven/bun:1` to
`sha256:5ff609364c049b54eb0ff560ec96319729a972078ef2c755d758f0c6ef89c2d6`,
`uv:python3.12-bookworm-slim` to
`sha256:e5b65587bce7de595f299855d7385fe7fca39b8a74baa261ba1b7147afa78e58`,
`python:3.12-slim-bookworm` to
`sha256:0f5b26b9518d002b6173fd61daad821fa340635ebfec5bba471013f9ca114579`,
and the copied `uv` binary to
`sha256:88bc6eb1ccd4b82efd0e1b530caffabddf50dc2bf612e66c14ea25b8ee8a4d3d`.

Verify the upstream release before building the fork:

```sh
git ls-remote --tags https://github.com/HKUDS/LightRAG.git v1.5.6
cosign verify ghcr.io/HKUDS/LightRAG:v1.5.6 \
  --certificate-identity-regexp '^https://github.com/HKUDS/LightRAG/.github/workflows/(docker-publish|docker-build-manual|docker-build-lite)\\.yml@refs/.+$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```
