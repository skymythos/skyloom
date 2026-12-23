# AI Employees

> Configure AI employee roles, models, and tools, then refine capabilities safely through experience analysis and explicit human approval.

> Official URL: https://skymythos.ai/docs/employees/

AI Employees package recurring, standardized team roles into reusable definitions. When a definition is shared across a workspace, each member still runs tasks under their own context and authorization—combining repeatable methods with strict credential isolation.

## Employee Capability Model

Open **AI Employees** (`my-ai?section=employees`) from the primary rail to browse workspace or organization-public employees, or click **Create Employee** to open the creation form. Each AI employee comprises six fields:

| Field | Purpose & Authoring Guidance |
| --- | --- |
| Name | Clearly identifies the role (e.g., "Customer Feedback Analyst" or "Compliance Pre-Reviewer"). |
| Visibility | Controls whether the definition is personal, workspace-scoped, or organization-public (subject to admin permissions). |
| Description | One-line summary of strengths and output style for directory discovery (optional). |
| Prompt | Operating instructions: expected inputs, step-by-step method, output format, and when to pause for human confirmation. |
| Model | Selected from active compatible models in your deployment so execution adapts to the right protocol. |
| Capabilities | Linked knowledge bases, Skills, or MCP tools—always start with the minimal scope required for the role. |

> **Screenshot**: Key configuration and collaboration controls in the AI Employees workbench
> - 1. **Hired employees and create**: Browse employees or create one.
> - 2. **Start collaboration and actions**: Start work with the selected employee or open its actions.
> - 3. **Role prompt and capabilities**: Edit the Prompt, Skills and model; connect systems, train and validate from the same page.

> **Save-to-Activate Contract**
> Submitting a valid Name, Prompt, and available Model saves the employee immediately—there is no separate "publish employee" step required. Seeing a shared employee in the directory does not automatically grant access to its external tool credentials; runtime checks still enforce the caller's permissions.

## Create an Employee

Select **Create Employee** to draft with the assistant or configure the employee manually. The manual wizard has three steps:

1. **Teach**: Enter the name, responsibility and instructions, then select Skills and a model. Name, instructions and model are required.
2. **Connect systems**: Select MCP capabilities as needed and check tool permissions.
3. **Trial**: Optionally run a trial and review its output, then finish creation. A trial is not required to create the employee.

Describe the role, inputs, steps, deliverable format and human approval boundaries in the instructions. After creation, adjust the configuration and train it from the employee detail page.

## Training Existing Employees & Boundaries

Both editions let you select **Train Employee Definition** on a personal AI employee’s detail page to refine its instructions using verified experience. To remember your own preferences, use [personal memory](en/features/memory.md).

### Select Experience & State Training Goal

Pick verified work experience entries for the target employee and state which steps, constraints, or formatting habits should be strengthened.

### Review the Proposed Revision

The system generates an improvement proposal from the chosen evidence without altering the active employee configuration yet. Compare the proposed prompt against the current version.

### Explicitly Confirm & Save

Click **Confirm Training & Save Results** to commit the updated configuration to the employee definition.

> **What Training Means Under the Hood**
> Employee training distills effective working methods into updated prompts, rules, and capability bindings—it **does not modify underlying LLM weights**. Furthermore, active in-flight jobs preserve their launch-time configuration snapshots and are never silently mutated mid-run.

## Train an AI employee from its asset page

<Enterprise /> If you created the asset and have permission to maintain it, open training on its detail page. Select verified experience and review the proposed changes before saving.

## Starting Real Collaboration & FAQ

From an employee's detail page, inspect historical **Records**, **Memory**, **Experience**, and knowledge recall logs. Clicking **Start Collaboration** opens SkyBot pre-loaded with that employee's context—simply enter your concrete goal to begin. Before rolling out broadly, test the updated employee on a comparable small task and record human acceptance.

- **Empty Model List or Submit Error**: Ask an administrator to verify enabled gateway models; on transient fetch failures, use retry without discarding your form inputs.
- **Experience Entry Disabled**: Check the eligibility status reason (e.g., pending verification or version drift) and select valid sources rather than bypassing checks.
- **Training Conflict**: Reload the latest employee definition and status before retrying training instead of creating duplicate employees.

To prepare curated materials for your employees to query, continue to [Enterprise Knowledge & Memory System](en/features/knowledge-suite/knowledge.md).
