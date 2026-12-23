package assetlibrary

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// packageKinds 是以 ZIP 包发布的资产类型。包按摘要存入能力 BlobStore，资产内容只记录包的元数据。
var packageKinds = map[Kind]bool{KindSkill: true, KindCLI: true}

// ErrInvalidPackage 表示上传的 Skill 或 CLI 包没有通过校验。具体问题见 PackageError。
var ErrInvalidPackage = errors.New("invalid capability package")

// PackageError 列出包的校验问题，HTTP 层把它们返回给用户。
type PackageError struct {
	Issues []skillbundle.ValidationIssue
}

func (e *PackageError) Error() string {
	if len(e.Issues) == 0 {
		return ErrInvalidPackage.Error()
	}
	return ErrInvalidPackage.Error() + ": " + e.Issues[0].Message
}

func (e *PackageError) Unwrap() error { return ErrInvalidPackage }

func packageIssue(code, path, message string) *PackageError {
	return &PackageError{Issues: []skillbundle.ValidationIssue{{Code: code, Path: path, Message: message}}}
}

// PackageContent 是 Skill 和 CLI 资产的草稿与发布内容。
// 创建资产时内容是 {}，表示还没有上传包；上传后由服务端写入，用户不能直接编辑。
type PackageContent struct {
	// Digest 是包 ZIP 的 SHA-256，也是能力 BlobStore 中的键和 Release 的摘要。
	Digest      string `json:"digest,omitempty"`
	Size        int64  `json:"size,omitempty"`
	FileCount   int    `json:"fileCount,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	// Platform 只用于 CLI：any 或 GOOS/GOARCH。
	Platform string `json:"platform,omitempty"`
}

// ParsePackageContent 读取 Skill 或 CLI 资产的内容。
func ParsePackageContent(raw json.RawMessage) (PackageContent, error) {
	var value PackageContent
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil {
		return PackageContent{}, ErrInvalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return PackageContent{}, ErrInvalid
	}
	return value, nil
}

func validatePackageContent(raw json.RawMessage) error {
	value, err := ParsePackageContent(raw)
	if err != nil {
		return err
	}
	if value.Digest == "" {
		if value != (PackageContent{}) {
			return ErrInvalid
		}
		return nil
	}
	if !validDigest(value.Digest) || !namePattern.MatchString(value.Name) || value.Platform != "" && !skillbundle.ValidPlatform(value.Platform) {
		return ErrInvalid
	}
	return nil
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == value
}

// packageDigest 返回已校验内容中的包摘要。没有上传包时返回空字符串，发布检查会拒绝它。
func packageDigest(normalized json.RawMessage) string {
	value, err := ParsePackageContent(normalized)
	if err != nil {
		return ""
	}
	return value.Digest
}

// validatePackageRelease 要求发布前已经上传包，并且包的名称等于资产名称。
// Skill 的安装目录和 CLI 的日志都使用资产名称，两者一致才不会让 Agent 看到两个名字。
func validatePackageRelease(name, _ string, content json.RawMessage) error {
	value, err := ParsePackageContent(content)
	if err != nil {
		return err
	}
	if value.Digest == "" {
		return packageIssue("missing_package", "", "upload a package before you publish")
	}
	if value.Name != name {
		return packageIssue("name_mismatch", "", "package name "+value.Name+" must equal the asset name "+name)
	}
	return nil
}
