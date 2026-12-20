package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"go/version"
	"net/url"
	"regexp"
	"strings"
)

var RequirementPaths = []string{".java-version", "go.mod", "rust-toolchain.toml", "rust-toolchain", ".python-version", ".nvmrc", ".node-version", ".mvn/wrapper/maven-wrapper.properties", "gradle/wrapper/gradle-wrapper.properties"}

type Requirements struct {
	Versions map[Kind]string
	Inputs   []Input
}

func Detect(files map[string][]byte) (Requirements, error) {
	r := Requirements{Versions: map[Kind]string{}}
	for _, path := range RequirementPaths {
		content, ok := files[path]
		if !ok {
			continue
		}
		if len(content) > 64<<10 {
			return Requirements{}, wrapInvalid("%s exceeds 64KiB", path)
		}
		sum := sha256.Sum256(content)
		r.Inputs = append(r.Inputs, Input{Path: path, SHA256: "sha256:" + hex.EncodeToString(sum[:])})
	}
	set := func(kind Kind, path, value string) error {
		value = normalizeVersion(value)
		if !versionPattern.MatchString(value) {
			return wrapInvalid("%s declares unsupported %s version %q", path, kind, value)
		}
		if current := r.Versions[kind]; current != "" && current != value {
			return wrapInvalid("conflicting %s versions", kind)
		}
		r.Versions[kind] = value
		return nil
	}
	if b, ok := files[".java-version"]; ok {
		if err := set(Java, ".java-version", firstLine(b)); err != nil {
			return Requirements{}, err
		}
	}
	if b, ok := files["go.mod"]; ok {
		v, err := goVersion(string(b))
		if err != nil {
			return Requirements{}, err
		}
		if v != "" {
			if err = set(Go, "go.mod", v); err != nil {
				return Requirements{}, err
			}
		}
	}
	if b, ok := files["rust-toolchain.toml"]; ok {
		v := regexp.MustCompile(`(?m)^\s*channel\s*=\s*"([^"]+)"`).FindStringSubmatch(string(b))
		if len(v) != 2 {
			return Requirements{}, wrapInvalid("rust-toolchain.toml has no exact channel")
		}
		if err := set(Rust, "rust-toolchain.toml", v[1]); err != nil {
			return Requirements{}, err
		}
	} else if b, ok := files["rust-toolchain"]; ok {
		if err := set(Rust, "rust-toolchain", firstLine(b)); err != nil {
			return Requirements{}, err
		}
	}
	if b, ok := files[".python-version"]; ok {
		if err := set(Python, ".python-version", firstLine(b)); err != nil {
			return Requirements{}, err
		}
	}
	if b, ok := files[".nvmrc"]; ok {
		if err := set(NodeJS, ".nvmrc", firstLine(b)); err != nil {
			return Requirements{}, err
		}
	} else if b, ok := files[".node-version"]; ok {
		if err := set(NodeJS, ".node-version", firstLine(b)); err != nil {
			return Requirements{}, err
		}
	}
	for _, item := range []struct {
		path   string
		kind   Kind
		prefix string
	}{{".mvn/wrapper/maven-wrapper.properties", Maven, "apache-maven-"}, {"gradle/wrapper/gradle-wrapper.properties", Gradle, "gradle-"}} {
		if b, ok := files[item.path]; ok {
			v, err := wrapperVersion(string(b), item.prefix)
			if err != nil {
				return Requirements{}, wrapInvalid("%s: %v", item.path, err)
			}
			if err = set(item.kind, item.path, v); err != nil {
				return Requirements{}, err
			}
		}
	}
	return r, nil
}
func firstLine(b []byte) string {
	v := strings.TrimSpace(string(b))
	if i := strings.IndexByte(v, '\n'); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "go")
	return v
}
func goVersion(raw string) (string, error) {
	var language, toolchain string
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "go":
			language = fields[1]
		case "toolchain":
			toolchain = fields[1]
		}
	}
	if toolchain != "" {
		v := normalizeVersion(toolchain)
		if !versionPattern.MatchString(v) || !version.IsValid("go"+v) {
			return "", wrapInvalid("go.mod toolchain is not exact")
		}
		if language != "" && (!version.IsValid("go"+normalizeVersion(language)) || version.Compare("go"+v, "go"+normalizeVersion(language)) < 0) {
			return "", wrapInvalid("go.mod toolchain must satisfy the go minimum version")
		}
		return v, nil
	}
	if language != "" {
		if !version.IsValid("go" + normalizeVersion(language)) {
			return "", wrapInvalid("go.mod go version is invalid")
		}

		return normalizeVersion(language), nil
	}
	return "", nil
}
func wrapperVersion(raw, prefix string) (string, error) {
	var rawURL string
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "distributionUrl=") {
			rawURL = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "distributionUrl="))
			rawURL = strings.ReplaceAll(rawURL, "\\:", ":")
			break
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("distributionUrl must be credential-free HTTPS")
	}
	name := u.Path[strings.LastIndex(u.Path, "/")+1:]
	i := strings.Index(name, prefix)
	if i < 0 {
		return "", errors.New("distributionUrl has no recognized version")
	}
	value := name[i+len(prefix):]
	for _, suffix := range []string{"-bin.zip", "-all.zip", "-bin.tar.gz"} {
		value = strings.TrimSuffix(value, suffix)
	}
	if !versionPattern.MatchString(value) {
		return "", errors.New("distributionUrl version is not exact")
	}
	return value, nil
}
