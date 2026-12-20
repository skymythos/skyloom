package assetlibrary

import (
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

const OAuthCipherPrefix = oauthCipherPrefix

var (
	ContentDigest           = contentDigest
	MigrationFiles          = migrationFiles
	BuiltinMCPAsset         = builtinMCPAsset
	JSONBytesEqual          = jsonBytesEqual
	ValidateTemplateRelease = validateTemplateRelease
	ValidateMCPContent      = validateMCPContent
	NormalizeContent        = normalizeContent
	MustJSON                = mustJSON
	CanDelete               = canDelete
	TransformAssetSecrets   = transformAssetSecrets
	ValidDigest             = validDigest
	ValidatePackageContent  = validatePackageContent
	PackageDigest           = packageDigest
	ValidatePackageRelease  = validatePackageRelease
	ResolvedRelease         = resolvedRelease
	RegistrySkillAsset      = registrySkillAsset
)

type (
	MCPContent      = mcpContent
	MCPRemoteServer = mcpRemoteServer
)

func (a Asset) Clone() Asset { return a.clone() }

func (a *Asset) RefreshDraftProjectionForTest() { a.refreshDraftProjection() }

func SetRepository(s *Service, r Repository) { s.repository = r }

func GetRepository(s *Service) Repository { return s.repository }

func SetNow(s *Service, fn func() time.Time) { s.now = fn }

func SetSecretCipher(s *Service, c SecretCipher) { s.secretCipher = c }

func SetPackageStoreRaw(s *Service, p capabilityregistry.BlobStore) { s.packages = p }

func (s *Service) MCPPolicyForTest() mcpendpoint.Policy { return s.mcpPolicy }

func (s *MemoryBuiltinMCPPolicyStore) AuditCountForTest() int { return len(s.audit) }

func (a *AgentAuthority) ReaderForTest() Asset { return a.reader }
