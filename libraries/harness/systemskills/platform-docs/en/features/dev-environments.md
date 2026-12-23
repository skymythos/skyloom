# Cloud Computer & Local Connector

> Operate your persistent PVC-backed Cloud Computer with resource telemetry and cold-wake, plus the dedicated Local Connector for desktop VS Code, local browser, and desktop GUI automation.

> Official URL: https://skymythos.ai/docs/dev-environments/

To support continuous engineering, controlled collaboration with local desktop tools, and strict per-task isolation, SkyMythos organizes execution environments into **Cloud Computer**, **Local Connector**, **Group Sandboxes**, and **Task Sandboxes** under unified Control Plane governance.

## Execution Environments Compared

| Environment Type | Console Path | Ownership Boundary | Persistence & Integration Guarantee |
| --- | --- | --- | --- |
| Cloud Computer | `Cloud PC → My Cloud Computer` (`development-environments`) | Globally unique per `User` across workspaces | Persistent PVC & shared NFS cloud drive (`/workspace`, `/home/fusion`) surviving hibernation, cold-wake, tier changes, and pod rebuilds |
| Local Connector | `Cloud PC → My Cloud Computer → Local connection` (`development-environments?tab=connector`) | Paired with the user's own macOS or Windows tray app | Bridges explicitly consented local folders, desktop VS Code / `code-server`, background browser tabs, and guarded desktop GUI actions with full job auditing |
| Group Sandboxes <Enterprise /> | `Cloud PC → Group Sandbox` (`group-chats`) | Shared environment bound to collaborative or IM group threads | Lifecycle scoped to group collaboration sessions |
| Task Sandbox | Provisioned automatically by `Tasks` | One isolated sandbox pod per Task, separate from Cloud Computer | Holds runtime stage journals and artifacts; durable code outputs hand over via Git diffs and deliverables |

## Core Mechanics of Cloud Computer

1. **Frameless Cloud Computer Console & Resource Telemetry**: The Cloud Computer view provides a frameless workspace console tracking live CPU and memory trends, shared NFS drive usage, and a **Companion Cloud Tier** selector so engineers can right-size compute capacity.
2. **Idle Hibernation & Cold-Wake Lifecycle (`EnvironmentStatusPill`)**: Idle instances automatically hibernate to conserve cluster resources and wake cleanly on demand when opening sessions or IDEs, with `EnvironmentStatusPill` distinguishing provisioning, sleeping, waking, and ready phases while keeping persistent files intact.
3. **Governed Managed Services & Protocol Health Checks**: Platform-hosted entries (`Workspace API`, `Web Terminal`) come strictly from the frozen `Managed Service Manifest`—**never auto-exposing arbitrary open container ports**—and probe real protocol paths for `healthy`, `unhealthy`, `checking`, or `unknown` states.

> **Screenshot**: Cloud Computer overview showing PVC-backed storage, telemetry trends, and live Managed Services health checks
> - 1. **Cloud Computer and telemetry**: Review status, resources and persistent storage.
> - 2. **Start session and WebTerminal**: Start a session or open WebTerminal.
> - 3. **Managed services health**: Review Workspace API and Web Terminal health.

## Local Connector & Desktop Integration

Many real-world engineering and office workflows require reading local repositories, opening desktop IDEs, or driving authenticated local browsers and desktop software safely. Switch to **`Cloud PC → My Cloud Computer → Local connection`** (`development-environments?tab=connector`) to manage your desktop bridge:

- **macOS Menu Bar & Windows Win32 Tray Apps**: Lightweight native companion apps with real-time presence and **multi-cluster switching** across SkyMythos control planes.
- **Native Folder Picker & Local Command Output**: Grant folder access strictly through your OS native picker (no full-disk scanning) and inspect local command streams directly in Console.
- **One-Click Desktop VS Code & Browser `code-server`**: Jump straight into your local VS Code workspace or open browser-hosted `code-server` with zero manual SSH tunneling.
- **Local Browser & Desktop CUA (`local_connector_desktop`)**: Operate background browser tabs safely with Snapshot Epoch verification, and invoke desktop GUI actions bounded by explicit application redlines.
- **Durable Job Ledger**: Every folder read, local command, browser action, and desktop step records into a durable ledger for reconnect recovery and auditing.

> **Screenshot**: Local connection: client status and authorized project directories
> - 1. **Cloud Computer, Local Connector and extensions**: Switch between overview, local connection and Skill / MCP.
> - 2. **Desktop client status**: Review the paired client and its online status.
> - 3. **Authorized local directories**: Add, review or remove synchronized project directories.

> **Web Terminal & Local Access Boundaries**
> Cloud terminal access routes through the governed Sandbox Gateway Web Terminal without raw host port exposure; local capabilities operate exclusively inside user-approved directories, browser tabs, and non-redlined desktop applications.

## Daily Operations & Safe Runtime Upgrades

### Wake Cloud Computer or Pair Local Connector

Open **Cloud PC → My Cloud Computer**, wake the cloud instance if idle/hibernated, or open the **Local connection** tab to verify desktop client health. Once managed services report `healthy`, launch Web Terminal, VS Code, or bind the environment in SkyBot and Autopilot.

### Check Upgrade Notices

When platform ops release a new runtime image, check the Cloud Computer page for an available upgrade plan. Existing machines **are never forcibly restarted or swapped mid-session** when ops update platform templates.

### Apply Upgrades on Your Schedule

Once active terminal commands have finished, trigger the upgrade action. Because `/workspace` and `/home/fusion` reside on your persistent PVC and shared NFS storage, standard runtime upgrades preserve your files.

> **Where to Store Durable Files**
> Always place repositories and persistent scripts inside `/workspace` or `/home/fusion`. Files stored in ephemeral container paths like `/tmp` are lost whenever a pod is recreated.

If a PVC remains `Pending`, cold-wake stalls, or Local Connector shows offline, see [Troubleshooting & Diagnostics](en/faq-troubleshooting/troubleshooting.md).
