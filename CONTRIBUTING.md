# Contributing to SkyMythos

Thank you for your interest in contributing to **SkyMythos**! Please follow our [Code of Conduct](./CODE_OF_CONDUCT.md), review the [official documentation](https://skymythos.ai/docs/) ([中文文档](https://skymythos.ai/zh/docs/)), and read the development workflow and [Contributor License Agreement (CLA v1.0)](./CLA.md) before opening a Pull Request.

## Development Workflow & Pre-Push Checks

1. **Environment Setup**
   Install Go (version specified in `go.work`), Node.js 24, `pnpm` (version specified in root `package.json`), and repository tooling:
   ```bash
   make tools
   make quality-tools
   make install-git-hooks
   ```
2. **Contract-First Changes**
   - After modifying Protobuf contracts, run `make proto-generate` and verify with `make proto-check`.
   - After modifying OpenAPI definitions (`api/openapi/`), run `make openapi-generate` and verify with `make openapi-check`.
3. **Local Quality Gates**
   - Run unit tests for affected modules (each Go module independently via `GOWORK=off go test ./...`, and frontend tests via `pnpm test:web`).
   - Run `git hook run pre-push -- --force` before pushing to verify boundaries, static checks, formal verification manifest synchronization, and repository conventions.
4. **Security & Redaction**
   Never include real API keys, tokens, customer names, private internal domains, or personal absolute filesystem paths in code, test fixtures, commit messages, or documentation.

## Commit Conventions

Use English [Conventional Commits](https://www.conventionalcommits.org/) (for example, `feat: ...`, `fix(control-plane): ...`, `docs: ...`, `chore(formal): ...`).

---

## Contributor License Agreement (CLA)

SkyMythos Community Edition is distributed under the **SkyMythos Source-Available License** (see [LICENSE](./LICENSE)), alongside commercial Enterprise Edition licensing. By submitting any code, documentation, or other change (a "Contribution"), you agree to the following summary (full binding legal terms in [CLA.md](./CLA.md)):

1. **Originality & Authority** — Your Contribution is your original work (or you are authorized by the rights holder, including your employer where applicable) and, to your knowledge, does not infringe third-party intellectual property rights.
2. **Copyright & Patent License (Including Commercial Sublicensing)** — You grant SkyMythos a perpetual, worldwide, non-exclusive, royalty-free, irrevocable copyright and patent license to use, modify, distribute, and **sublicense** your Contribution under the repository's current license, any open-source license, or proprietary commercial licenses.
3. **Provided As-Is** — Unless required by applicable law, Contributions are provided `"AS IS"` without warranties of any kind.

If you are not authorized to accept the CLA (for example, under employer IP policies without approval), please do not submit a Pull Request. On your first Pull Request, reply with the exact comment below to sign automatically:

```text
I have read the CLA Document and I hereby sign the CLA
```
