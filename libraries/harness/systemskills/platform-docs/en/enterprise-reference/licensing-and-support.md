# Editions, Licensing & Support

> Compare Harness Community and Enterprise editions, learn how to self-host the Community Edition, and explore commercial licensing and support.

> Official URL: https://skymythos.ai/docs/licensing-and-support/

SkyMythos Harness is available as **Skyloom Community Edition** and **Skyloom Enterprise Edition**. This guide compares their licensing and deployment paths and explains usage visibility and support. You can also visit the [Pricing page](/pricing).

## Edition Comparison

| | Community Edition | Enterprise Edition |
| --- | --- | --- |
| **Product and license** | Skyloom Community Edition under the **SkyMythos Source-Available License**, with Additional Commercial Terms. | Skyloom Enterprise Edition is proprietary software under a separate written commercial agreement. |
| **Deployment and use** | Self-host and manage it yourself. The license permits free personal, academic, evaluation, and internal organizational use within its terms. | Private deployment and customization for the organization; an executed agreement is required for evaluation, staging, and production use. |
| **Capabilities** | Engineering tasks, managed agents, schedules, isolated sandboxes, knowledge search, built-in fixed RBAC roles, and personal employee training. | All Community features plus [custom roles and permission matrices](en/features/roles-permissions.md), [group collaboration](en/im-integration/index.md), [credential proxying](en/features/security-sandbox.md), [execution audits](en/features/observability.md), [team cost analysis](en/features/administration.md), [knowledge sync and quality checks](en/features/knowledge-suite/knowledge-sync.md) and [training from employee assets](en/features/employees.md). |
| **Support and start** | Follow the included documentation and [self-hosting steps](#community-self-hosting). | Delivery and support are agreed per project. [Discuss an enterprise project](/poc?enquiry=enterprise#main-content). |

Capabilities may vary by release and, for Enterprise Edition, by agreement. Model and infrastructure costs are separate from software licensing.

## Self-Host Community Edition

1. Obtain the Community Edition source from [github.com/skymythos/skyloom](https://github.com/skymythos/skyloom) and review the included `LICENSE` and `README.md`. If GitHub returns a 404, sign in with an account that has access or contact [licensing@skymythos.ai](mailto:licensing@skymythos.ai) for help obtaining the source.
2. Follow the README's Quick Start and prepare its dependencies, including the Kubernetes runtime used by `make run-local`. Run that command for a local environment, or follow the Kubernetes deployment guide for your own infrastructure.
3. Configure your selected model gateway and credentials, then create a task. Review your environment and outbound connections before using real data.

The Community license permits the uses described above, subject to its full terms. Providing a managed or multi-tenant service to third parties, commercial redistribution or paid client delivery, and removing, obscuring, or altering branding or license controls, or bypassing those controls, require separate written authorization. Independent third-party components retain their own licenses.

## Commercial Model & Two Engagement Paths

Enterprise Edition is delivered through **private deployment and customization**, scoped and quoted individually. Teams may start with a pilot or proceed to project scoping:

| Engagement Stage | Scope & Purpose | Evaluation & Quoting |
| --- | --- | --- |
| **Scenario Pilot (POC)** | End-to-end validation across 1–2 real departmental or engineering scenarios against agreed acceptance criteria | Evaluated and quoted individually based on pilot scope and integration setup |
| **Enterprise Production Deployment** | Private deployment on your infrastructure with agreed customization and integration | Quoted individually by deployment topology, users, and integration scope |

## Three Clear Cost Boundaries

1. **Commercial Software Licensing**: Enterprise Edition licensing and its scope are defined in the written agreement.
2. **Deployment & Enterprise Integration**: Infrastructure onboarding, enterprise SSO/IM wiring, and custom integration services are scoped transparently per delivery.
3. **Direct Model Billing**: SkyMythos connects to your own or chosen LLM and Embedding gateways—underlying model inference fees are settled directly with your model provider.

## Monitoring Usage & Cost Attribution

Members and administrators track usage through two role-appropriate Console views:

- **Execution-Level View (`Observability → Usage & Cost`)**: Members inspect input/output tokens and known costs (where model pricing metadata is configured) across authorized SkyBot Turns, Tasks, and Automation Runs (see [Observability](en/features/observability.md)).
- <Enterprise /> **Team cost analysis** under `Team → Cost Analysis` breaks down model spend by member for users with the relevant permission. Both editions include [member usage](en/features/administration.md).

> **Screenshot**: Authorized members can inspect team usage, cost breakdowns (Enterprise), and model quotas under Team Settings
> - 1. **Team navigation**: Open members, usage, quotas and OpenAPI keys. Cost analysis requires Enterprise.
> - 2. **Workspace identity**: Edit the workspace name and description.
> - 3. **Save settings**: Save workspace details.

> **About Unknown Cost Entries**
> If a run shows missing or unknown cost fields, it means model pricing metadata was not configured or telemetry ingestion was incomplete—**it never implies zero model spend**.

## Contact & Enterprise Support Channels

- **Request a POC Pilot**: Visit [Request a POC](/poc) to share your organization, target scenarios, and acceptance goals.
- **Enterprise Project & Quote Inquiry**: Use the [Enterprise Inquiry Form](/poc?enquiry=enterprise#main-content) to discuss private deployment, customization, and commercial quotes.
- **Technical Assistance**: Before reaching out on a runtime or cluster issue, compile a fully sanitized diagnostic report following [Error Prompts & Troubleshooting](en/faq-troubleshooting/troubleshooting.md)—never include plaintext tokens or confidential payloads.
