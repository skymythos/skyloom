# Troubleshooting

> Quick triage table for common Console prompts alongside deep diagnostics for Kubernetes clusters, images, persistent storage, models, and knowledge.

> Official URL: https://skymythos.ai/docs/troubleshooting/

When something blocks your workflow or deployment, start with the **UI Error Prompts Quick Triage** table below, then move down to **Infrastructure Diagnostics** if the issue lies in the cluster or backing gateways.

## 1. Console Error Prompts Quick Triage

| UI Symptom / Prompt | Common Root Cause | Recommended Action |
| --- | --- | --- |
| **No Models Listed / Missing Model Error** | No gateway model matches the surface's supported protocols, or fetch failed | Retry fetch while keeping form data; ask ops to verify [Model Gateways](en/features/models-tools.md) protocol overlap |
| **Create Task Button Disabled** | Missing personal model/Git token, missing repo read permission, or unfilled Flow inputs | Fix each highlighted form error directly; never swap in someone else's admin token |
| **Required Connector / MCP Disconnected** | The selected tool needs personal identity, OAuth, or credentials that the caller has not configured | Follow the account binding prompt. Complete enterprise connector or OAuth authorization under [Connectors](en/features/connectors.md), or configure other personal MCP credentials in the personal environment, then retry |
| **Menu or Action Unavailable / Permission Denied** | The current workspace, member role, or resource scope does not allow the operation. The feature may also be unavailable in this edition | Check the workspace and resource ownership, then review [Roles and Permissions](en/features/roles-permissions.md). Contact the appropriate administrator if access needs to change |
| **Skill Import Shows a Draft Snapshot or No Installation** | Automatic publication failed, the version conflicts, or automatic installation did not complete | For a draft snapshot, choose **Edit**, fix the issue, and publish a formal version. If it is not installed, install it from the detail page. See [Capabilities](en/features/marketplace-connectors.md) |
| **Request Timeout / Unknown Receipt State** | Network drop or delayed backend ack | Preserve prompt text and refresh status first before re-submitting duplicates |
| **Saved Document Missing from Search** | Saved as draft only, indexing still processing/failed, or lacking read scope | Publish a new release per document, wait for `Searchable`, and verify the Embedding Gateway |
| **Experience Entry Disabled in Form** | Experience status is pending verification, ineligible, or version-drifted | Read the eligibility badge reason and select valid sources instead |
| **Background Work Continues After Stopping** | Clicking Stop on a Project main thread halts the coordinator turn only | Open the active worker thread or task detail view to stop background work directly |

### Roles and permissions FAQ

- **Why do members of the same workspace see different actions?** Available actions depend on effective roles, resource ownership, and access scope. Check the signed-in account and current workspace, then ask an administrator to review the required permissions and resource access rules.
- **Can Community users create custom roles?** Community uses fixed built-in roles. Enterprise supports custom roles and multiple role assignments. See [Roles and Permissions](en/features/roles-permissions.md) for built-in responsibilities and configuration steps.

## 2. Baseline Diagnostics & Cluster Read-Only Checks

Record the **product version, Kubernetes context, namespace, timestamp**, and **affected work surface**, then run these read-only checks (assuming an active port-forward or ingress for `/readyz`):

```bash
helm --kube-context minikube-ubuntu -n fusion status fusion
kubectl --kube-context minikube-ubuntu -n fusion get deploy,pod,svc,pvc,job
kubectl --context minikube-ubuntu get crd sandboxes.agents.x-k8s.io
curl --fail http://localhost:8080/readyz
```

## 3. Infrastructure Topic-Based Troubleshooting

### 1. Preflight Fails, Sandbox Creation Blocks, or Network Isolation Issues

- Verify `kubeconfig` context and RBAC permissions; if `sandboxes.agents.x-k8s.io` is missing, install the Agent Sandbox Controller per prerequisites.
- CRD presence alone does not prove runtime readiness—inspect controller logs and verify a real Sandbox pod schedules.
- For gVisor, worker nodes must have working `runsc` handlers installed; `NetworkPolicy` requires CNI enforcement. Never bypass preflight checks.

### 2. ImagePullBackOff or Startup Timeouts

- Check node CPU architecture (`amd64`/`arm64`), pinned digest spelling, **worker node** registry connectivity (local `docker login` does not authorize cluster nodes), and namespace `imagePullSecrets`.
- Inspect `kubectl describe pod` events when init containers stall instead of blindly raising timeouts.

### 3. Unbound PVC Persistent Storage or Missing Files After Restart

- Inspect PVC binding state, `StorageClass`, and volume identity, and verify files live inside `/workspace` or `/home/fusion` (paths like `/tmp` are wiped on pod recreation).
- **Never delete an existing PVC or substitute an empty volume to force a pod to start.** Retain existing Secrets, configs, and backups during recovery.

### 4. Console Loads, But Models or Knowledge Retrieval Fail

- Passing `/healthz` and `/readyz` only verifies core process liveness. Check AI Gateway Base URL, declared protocol compatibility, active credentials, and quotas with a minimal request.
- For empty knowledge results, check publication status, `Searchable` index state, active Embedding Gateway + LightRAG, initialized `Organization ID` in `site.yaml`, and caller permissions.

### 5. Port-Forward Previews, Cookies, or Enterprise OAuth Callbacks Fail

- Verify browser Origin matches `publicURL`, check registered callback paths (e.g., `/auth/enterprise/lark/callback`), and keep valid TLS chains instead of skipping verification.
- If only legacy tasks or older Cloud Computers fail after an upgrade, inspect their pinned `runtimeImageId` compatibility; if Local Connector shows offline, verify the selected cluster in your macOS/Windows tray app.

## 4. Writing a Useful, Sanitized Issue Report

When escalating an issue, prepare a concise, **fully sanitized** report:

1. **Environment & Reproduction**: Product version, cluster context/namespace, timestamp window, surface, and exact reproduction steps.
2. **Expected vs. Actual Behavior**: Expected outcome, UI errors, and read-only command outputs (keeping "stop accepted," "process exited," and "work succeeded" distinct).
3. **Strict Secret Scrubbing**: **Always strip** API keys, Git tokens, OAuth secrets, personal data, and private document contents before sharing logs.

Once ready, reach out via [Contact & POC](/poc) or check [Editions, Licensing & Support](en/enterprise-reference/licensing-and-support.md); revisit [Enterprise Readiness & POC](en/enterprise-reference/private-deployment.md) to double-check setup and data flow boundaries.
