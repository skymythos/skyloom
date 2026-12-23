# Security Policy

Because SkyMythos orchestrates autonomous coding agents inside isolated sandboxes and manages enterprise credentials, execution isolation and authorization boundaries are top priorities.

## Reporting a Vulnerability

**Please do not disclose unpatched security vulnerabilities in public GitHub Issues, Pull Requests, or public discussions.**

Report potential security issues privately through either channel:

- Email: **`security@skymythos.ai`**
- **GitHub Private Vulnerability Reporting** (Security Advisories tab in this repository)

### Security Scope

We particularly welcome reports covering:

- **Sandbox & Execution Isolation** — Agent Sandbox / E2B container escapes, `NetworkPolicy` bypasses, or unauthorized writes outside read-only mounts.
- **Credential & Secret Protection** — Leakage of LLM Gateway API keys, Git credentials, or enterprise OAuth secrets/tokens in responses, logs, or telemetry.
- **Identity & Multi-Workspace Authorization** — Cross-workspace read/write escalation, RBAC bypasses, enterprise OAuth/OBO callback forgery, or session hijacking.
- **Archive & Command Injection** — Path traversal (Zip Slip) in Skill/Artifact archive extraction, or MCP/CLI argument injection.

For an overview of isolation layers and trust boundaries, see [Technical Architecture & Security Boundaries](https://skymythos.ai/docs/architecture/) and [Sandbox Security](https://skymythos.ai/docs/security-sandbox/).

### What to Include

Please include affected component/version (or commit SHA), reproduction steps or proof-of-concept, potential impact, and any suggested remediation. We will acknowledge receipt, investigate confidentially, and coordinate a fix before public disclosure.
