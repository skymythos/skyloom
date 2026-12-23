# Roles and permissions

> Understand built-in Community roles and Enterprise custom roles, member grants, authorization audit, and IdP group mappings.

> Official URL: https://skymythos.ai/docs/roles-permissions/

Decide whether the member needs to administer the platform or work within a specific workspace. The menus they see depend on their permissions and the installed edition.

## Built-in roles

Both editions include six built-in roles. Community Edition fixes their permissions. In Enterprise Edition, administrators can adjust the defaults in the permission matrix. Key administrative permissions remain protected.

**Platform roles**

- **Admin** manages platform users, infrastructure, and shared resources across workspaces. Enterprise admins can also manage roles.
- **Operations** maintains workspaces, model gateways, connectors, and sandboxes. By default, this role cannot manage users or roles.
- **Member** uses authorized workspaces without platform administration privileges.

**Workspace roles**

- **Admin** manages members, settings, and resources in one workspace. Content permissions and privacy rules still apply to captured runs.
- **Member** creates and edits authorized resources. Members can generally delete only resources they created.
- **Viewer** has read-only access to authorized resources and basic metrics.

Platform roles and workspace membership apply separately. Resource ownership, private sessions, and credentials also have their own access rules. See [Team administration](en/features/administration.md) for member usage and Enterprise cost analysis.

## Create and assign custom roles

<Enterprise /> Use **Platform → Roles & permissions** to manage platform roles, global workspace templates, and authorization audit logs. Use **Team → Roles & permissions** to inspect inherited templates and manage roles local to the current workspace. Global templates are read-only in a workspace. Create a workspace role to tailor one.

> **Screenshot**: Select a workspace template, then search by name or permission key. The examples use sample data.

### Create a workspace role

A delivery reviewer needs to view tasks without running or deleting them. In **Team → Roles & permissions**, select **New custom role**. Enter a display name and a slug such as `delivery_reviewer`. Start with the Viewer role. After creating the role, review its read, write, execute, and delete permissions in the matrix and save your changes.

Cloning copies the template's permissions. If the reviewer only needs task access, start with a blank role and select just the permissions required. For deletion, distinguish resources the member created from any resource.

> **Screenshot**: The base role sets the initial permissions. Review them after creation.

Three global workspace templates offer starting points for common responsibilities:

| Template | Typical use |
| --- | --- |
| Security auditor | Reviews metrics, traces, and permitted run content without business write access by default. |
| Knowledge governor | Manages knowledge bases, synchronization, and quality governance. |
| FinOps analyst | Reviews team usage and costs without business write access or run content auditing. |

### Assign roles and verify access

1. Assign platform roles under **Platform → Global members** or workspace roles under **Team → Members**. You can also select multiple workspace roles when inviting someone.
2. Permissions from roles in the same scope add up. For example, adding FinOps analyst to a workspace member grants access to team costs while preserving existing collaboration rights. For read-only access, check whether any other role still grants write permissions.
3. Save and sign in as a test member. Check which pages are visible, try an allowed action, and verify that a restricted action is denied. Under **Platform → Roles & permissions → Audit logs**, check the actor, action, target, and scope.

> **Screenshot**: Review every selected role before saving to avoid granting extra permissions.

> **Grant and administrator safeguards**
> A person creating, changing, or assigning a role can grant only permissions they hold in the same scope. The same subset check applies when removing an existing role. At least one administrator must remain. Built-in roles and their safeguard permissions cannot be deleted. Reassign members before deleting a custom role that is still assigned.

## Configure IdP group mappings

<Enterprise /> An authorized platform administrator can add a rule under **Platform → Roles & permissions → IdP group mappings**. Select Feishu, Lark, or Slack, enter an external group or department ID returned by the identity provider, and choose a platform or workspace scope and target role. Workspace mappings also require the target workspace ID.

> **Screenshot**: Match the group ID returned by the identity provider. Check the destination workspace and role.

When an enterprise login returns a group that matches a rule, the mapped role is added. Auto-provisioning itself joins new members to `Public Workspace`. Group mappings can additionally grant platform or other workspace roles. Sign in as a test member and check the resulting roles and available entries.

Do not assume existing grants are revoked when a member leaves an external group or a mapping is deleted. Review affected members' current roles and adjust them as needed. Creating and deleting mappings are also subject to the grant subset check. See [Enterprise IM integration](en/im-integration/index.md) for login setup.
