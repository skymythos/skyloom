package skillbundle

import (
	"errors"
	"regexp"
	"strings"
)

// CLI 包布局：根目录的 CLI.md 描述命令，bin/ 下的每个文件都是一个命令。
// Worker 安装时设置命令的可执行位，所以编译器不保存文件权限。
const (
	CLIManifest   = "CLI.md"
	CLICommandDir = "bin/"
	// PlatformAny 表示命令不依赖执行平台，例如 Shell 脚本。
	PlatformAny = "any"
)

// CLI 包的命令可以是编译后的二进制文件，所以上限比 Skill 大。
const (
	CLIMaxFileBytes  = int64(16 << 20)
	CLIMaxTotalBytes = int64(16 << 20)
)

// CLILimits 是 CLI 包的默认上限。
var CLILimits = Limits{MaxEntries: DefaultMaxEntries, MaxFileBytes: CLIMaxFileBytes, MaxTotalBytes: CLIMaxTotalBytes}

const (
	CodeMissingCLI      = "missing_cli"
	CodeMissingCommands = "missing_commands"
	CodeInvalidCommand  = "invalid_command"
)

var platformPattern = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)

// CompileCLI 校验 CLI 包并生成确定的 ZIP。CLI.md 的 frontmatter 必须有 name、description、
// version 和 platform；platform 是 any 或 GOOS/GOARCH，例如 linux/arm64。bin/ 下至少有一个命令文件。
func (compiler *Compiler) CompileCLI(input []File) (Result, error) {
	files, report := compiler.validate(input, false)
	if report.Valid {
		report = checkCLI(files, report)
	}
	return archiveResult(files, report)
}

func checkCLI(files []File, report ValidationReport) ValidationReport {
	manifest, commands := false, 0
	for _, file := range files {
		switch {
		case !file.Mode.IsRegular():
		case file.Path == CLIManifest:
			manifest = true
			report = checkCLIManifest(file.Content, report)
		case strings.HasPrefix(file.Path, CLICommandDir):
			commands++
			report = checkCommandPath(file.Path, report)
		}
	}
	if !manifest {
		report.add(CodeMissingCLI, CLIManifest, "root CLI.md is required and must be a regular file")
	}
	if commands == 0 {
		report.add(CodeMissingCommands, CLICommandDir, "CLI package needs at least one command file under bin/")
	}
	report.Valid = len(report.Errors) == 0
	return report
}

func checkCLIManifest(content []byte, report ValidationReport) ValidationReport {
	metadata, err := parseCLIFrontmatter(content)
	if err != nil {
		report.add(CodeInvalidFrontmatter, CLIManifest, err.Error())
		return report
	}
	report.Metadata = metadata
	return report
}

// checkCommandPath 要求命令直接放在 bin/ 下。Worker 把每个命令链接到同一个 PATH 目录，子目录没有对应位置。
func checkCommandPath(path string, report ValidationReport) ValidationReport {
	if strings.Contains(strings.TrimPrefix(path, CLICommandDir), "/") {
		report.add(CodeInvalidCommand, path, "command files must be directly under bin/")
	}
	return report
}

func parseCLIFrontmatter(content []byte) (Metadata, error) {
	values, err := frontmatterValues(content, CLIManifest)
	if err != nil {
		return Metadata{}, err
	}
	metadata := Metadata{Name: strings.TrimSpace(values["name"]), Description: strings.TrimSpace(values["description"]), Version: strings.TrimSpace(values["version"]), Platform: strings.TrimSpace(values["platform"])}
	if err = checkCommonMetadata(metadata); err != nil {
		return Metadata{}, err
	}
	if !semverPattern.MatchString(metadata.Version) {
		return Metadata{}, errors.New("frontmatter version is required and must be SemVer")
	}
	if !ValidPlatform(metadata.Platform) {
		return Metadata{}, errors.New(`frontmatter platform is required and must be "any" or GOOS/GOARCH, for example linux/arm64`)
	}
	return metadata, nil
}

// ValidPlatform 报告 value 是否是 CLI 包可以声明的平台。
func ValidPlatform(value string) bool {
	return value == PlatformAny || platformPattern.MatchString(value)
}
