package platformconfighttp

import (
	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
)

// These assertions keep main composition honest without coupling this adapter
// to the legacy RPC Services aggregate.
var (
	_ LLMGateway             = (*llmgateway.Registry)(nil)
	_ GitConnector           = (*gitconnector.Registry)(nil)
	_ SandboxRuntime         = (*sandboxsettings.Service)(nil)
	_ SandboxCatalog         = (*sandboxcatalog.Service)(nil)
	_ Toolchains             = (*toolchain.Service)(nil)
	_ KnowledgeConfiguration = (*knowledge.Service)(nil)
	_ UserState              = (*userstate.Service)(nil)
	_ ModelPolicies          = (*modelpolicy.Service)(nil)
	_ ConnectorDefinitions   = (*connectordefinition.Service)(nil)
)
