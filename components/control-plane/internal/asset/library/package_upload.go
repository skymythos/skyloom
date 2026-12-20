package assetlibrary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// ErrPackageStoreUnavailable 表示服务没有配置能力 BlobStore，不能接收包。
var ErrPackageStoreUnavailable = errors.New("capability package store is unavailable")

// packageLimits 是每种包的上限。Skill 沿用旧注册表的 4 MiB；CLI 可以包含编译后的命令，上限更大。
var packageLimits = map[Kind]skillbundle.Limits{KindSkill: skillbundle.DefaultLimits, KindCLI: skillbundle.CLILimits}

// MaxPackageArchiveBytes 是任何包 ZIP 的最大字节数，HTTP 层用它限制请求体。
var MaxPackageArchiveBytes = maxArchiveBytes(skillbundle.CLILimits)

// UploadPackageRequest 上传 Skill 或 CLI 包的 ZIP，替换资产的草稿。
type UploadPackageRequest struct {
	SaveCurrent      bool
	TargetScope      Scope
	WorkspaceID      string
	AssetID          string
	Scope            Scope
	Archive          []byte
	ExpectedRevision uint64
}

// SetPackageStore 设置存放包的能力 BlobStore。包按 SHA-256 存放，
// 控制面的 /internal/capabilities/<digest> 从同一个存储提供下载。
func (s *Service) SetPackageStore(store capabilityregistry.BlobStore) error {
	if s == nil || store == nil {
		return ErrInvalid
	}
	s.packages = store
	return nil
}

// UploadPackage 编译上传的包，把确定的 ZIP 按摘要存入 BlobStore，再把包的元数据写入草稿。
// 同样的文件内容总是得到同样的摘要，与上传的 ZIP 中的时间和文件顺序无关。
func (s *Service) UploadPackage(ctx context.Context, principal identity.Principal, request UploadPackageRequest) (Asset, error) {
	if request.TargetScope != "" && (!request.SaveCurrent || !request.TargetScope.Valid()) {
		return Asset{}, ErrInvalid
	}
	if s.packages == nil {
		return Asset{}, ErrPackageStoreUnavailable
	}
	value, err := s.draftTarget(ctx, principal, request.AssetID, request.Scope, request.ExpectedRevision)
	if err != nil {
		return Asset{}, err
	}
	if !packageKinds[value.Kind] {
		return Asset{}, ErrInvalid
	}
	compiled, err := compilePackage(value.Kind, request.Archive)
	if err != nil {
		return Asset{}, err
	}
	if compiled.Metadata.Name != value.Name {
		return Asset{}, packageIssue("name_mismatch", manifestFor(value.Kind), "package name "+compiled.Metadata.Name+" must equal the asset name "+value.Name)
	}
	if err = s.storePackage(ctx, compiled); err != nil {
		return Asset{}, err
	}
	content, err := json.Marshal(packageContentOf(compiled))
	if err != nil {
		return Asset{}, err
	}
	if request.SaveCurrent {
		return s.saveCurrent(ctx, principal, value, content, request.TargetScope, request.WorkspaceID, "asset.saved")
	}
	return s.writeDraft(ctx, principal, value, content, "package.uploaded")
}

func compilePackage(kind Kind, archive []byte) (skillbundle.Result, error) {
	compiler, err := skillbundle.New(packageLimits[kind])
	if err != nil {
		return skillbundle.Result{}, err
	}
	files, report := compiler.ReadZIP(archive)
	if !report.Valid {
		return skillbundle.Result{}, &PackageError{Issues: report.Errors}
	}
	compile := compiler.Compile
	if kind == KindCLI {
		compile = compiler.CompileCLI
	}
	result, err := compile(files)
	if err != nil {
		return skillbundle.Result{}, &PackageError{Issues: result.Report.Errors}
	}
	return result, nil
}

func (s *Service) storePackage(ctx context.Context, compiled skillbundle.Result) error {
	blob, err := s.packages.Put(ctx, bytes.NewReader(compiled.Archive), int64(len(compiled.Archive)))
	if err != nil {
		return fmt.Errorf("store capability package: %w", err)
	}
	if blob.SHA256 != compiled.SHA256 {
		return capabilityregistry.ErrBlobIntegrity
	}
	return nil
}

func packageContentOf(compiled skillbundle.Result) PackageContent {
	return PackageContent{
		Digest: compiled.SHA256, Size: int64(len(compiled.Archive)), FileCount: compiled.Report.FileCount,
		Name: compiled.Metadata.Name, Description: compiled.Metadata.Description, Version: compiled.Metadata.Version, Platform: compiled.Metadata.Platform,
	}
}

func manifestFor(kind Kind) string {
	if kind == KindCLI {
		return skillbundle.CLIManifest
	}
	return "SKILL.md"
}

func maxArchiveBytes(limits skillbundle.Limits) int64 {
	return limits.MaxTotalBytes + int64(limits.MaxEntries)*512
}

// createContent 归一化新资产的草稿内容。Skill 和 CLI 只能以 {} 创建：
// 包的摘要和名称只能由 UploadPackage 在编译并存储包之后写入，
// 否则用户可以声明任意摘要（例如别的租户的包）并发布它。
func (s *Service) createContent(kind Kind, raw []byte) (json.RawMessage, error) {
	content, _, err := normalizeContent(kind, raw, s.mcpPolicy)
	if err != nil {
		return nil, err
	}
	if packageKinds[kind] && string(content) != "{}" {
		return nil, ErrInvalid
	}
	return content, nil
}

// requireStoredPackage 在发布 Skill 或 CLI 前确认包已存入 BlobStore。
// 发布后调度会为这个摘要签发下载令牌，所以摘要必须指向本服务存储过的包。
func (s *Service) requireStoredPackage(ctx context.Context, content json.RawMessage) error {
	if s.packages == nil {
		return ErrPackageStoreUnavailable
	}
	reader, _, err := s.packages.Open(ctx, packageDigest(content))
	if errors.Is(err, capabilityregistry.ErrBlobNotFound) {
		return packageIssue("package_not_stored", "", "the package is not in the capability store; upload it again before you publish")
	}
	if err != nil {
		return fmt.Errorf("open capability package: %w", err)
	}
	return reader.Close()
}
