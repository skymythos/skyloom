package managed

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

const (
	maxSkillPackageEntries = 512
	maxPackageRedirects    = 5
)

var blockedMetadataHosts = map[string]struct{}{
	"metadata":                 {},
	"metadata.google.internal": {},
	"100.100.100.200":          {},
}

var awsIMDSv6IP = net.ParseIP("fd00:ec2::254")

// ResolveContainedSandboxPath validates candidate stays strictly within workDir (and outside runtime secret dirs).
func ResolveContainedSandboxPath(workDir, candidate string) (cleanRel, remotePath string, err error) {
	baseDir := path.Clean(firstNonEmpty(workDir, "/workspace/repo"))
	if !path.IsAbs(baseDir) || baseDir == "/" || isForbiddenRuntimePath(baseDir) {
		return "", "", fmt.Errorf("%w: invalid workspace directory %q", ErrInvalidSpec, workDir)
	}
	norm := strings.ReplaceAll(strings.TrimSpace(candidate), "\\", "/")
	if norm == "" || strings.ContainsRune(norm, '\x00') {
		return "", "", fmt.Errorf("%w: invalid sandbox path %q", ErrInvalidSpec, candidate)
	}
	if path.IsAbs(norm) {
		return resolveContainedAbsolutePath(baseDir, norm, candidate)
	}
	return resolveContainedRelativePath(baseDir, norm, candidate)
}

func resolveContainedAbsolutePath(baseDir, norm, raw string) (string, string, error) {
	abs := path.Clean(norm)
	if !strings.HasPrefix(abs, baseDir+"/") || isForbiddenRuntimePath(abs) {
		return "", "", fmt.Errorf("%w: path %q escapes workspace %q", ErrInvalidSpec, raw, baseDir)
	}
	return strings.TrimPrefix(abs, baseDir+"/"), abs, nil
}

func resolveContainedRelativePath(baseDir, norm, raw string) (string, string, error) {
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", "", fmt.Errorf("%w: path %q escapes workspace %q", ErrInvalidSpec, raw, baseDir)
	}
	joined := path.Join(baseDir, cleaned)
	if !strings.HasPrefix(joined, baseDir+"/") || isForbiddenRuntimePath(joined) {
		return "", "", fmt.Errorf("%w: path %q escapes workspace %q", ErrInvalidSpec, raw, baseDir)
	}
	return cleaned, joined, nil
}

func isForbiddenRuntimePath(cleanAbs string) bool {
	return cleanAbs == sandboxConfigBaseDir || strings.HasPrefix(cleanAbs, sandboxConfigBaseDir+"/")
}

func validatePackageDownloadURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return nil, fmt.Errorf("%w: invalid capability download URL", ErrInvalidSpec)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("%w: unsupported capability download scheme %q", ErrInvalidSpec, parsed.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return nil, fmt.Errorf("%w: capability download host is required", ErrInvalidSpec)
	}
	if _, blocked := blockedMetadataHosts[host]; blocked {
		return nil, fmt.Errorf("%w: capability download host %q is blocked", ErrInvalidSpec, host)
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedMetadataIP(ip) {
		return nil, fmt.Errorf("%w: capability download address %q is blocked", ErrInvalidSpec, host)
	}
	return parsed, nil
}

func isBlockedMetadataIP(ip net.IP) bool {
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() ||
		(awsIMDSv6IP != nil && ip.Equal(awsIMDSv6IP))
}

func packageDownloadCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxPackageRedirects {
		return fmt.Errorf("%w: too many capability download redirects", ErrInvalidSpec)
	}
	if _, err := validatePackageDownloadURL(req.URL.String()); err != nil {
		return err
	}
	if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del("Authorization")
	}
	return nil
}

func applyTranscriptSanitizer(sanitize transcriptstore.SanitizerFunc, rec transcriptstore.EventRecord) (transcriptstore.EventRecord, error) {
	if sanitize == nil {
		return rec, nil
	}
	out, err := sanitize(rec)
	if err != nil {
		return rec, err
	}
	out.Seq = rec.Seq
	if out.ObservedAt.IsZero() {
		out.ObservedAt = rec.ObservedAt
	}
	return out, nil
}

func sanitizeNodeOutputText(sanitize transcriptstore.SanitizerFunc, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || sanitize == nil {
		return trimmed
	}
	rec, err := sanitize(transcriptstore.EventRecord{Kind: "acp.output", Payload: []byte(trimmed)})
	if err != nil {
		return trimmed
	}
	return strings.TrimSpace(string(rec.Payload))
}

func wrapMaterializationSanitizer(base transcriptstore.SanitizerFunc, opts RemoteACPOptions) transcriptstore.SanitizerFunc {
	secrets := collectMaterializedSecrets(opts)
	if len(secrets) == 0 {
		return base
	}
	secretBytes := make([][]byte, len(secrets))
	for i, s := range secrets {
		secretBytes[i] = []byte(s)
	}
	return func(rec transcriptstore.EventRecord) (transcriptstore.EventRecord, error) {
		var err error
		if base != nil {
			rec, err = base(rec)
			if err != nil {
				return rec, err
			}
		}
		if len(rec.Payload) == 0 || !payloadContainsAnySecret(rec.Payload, secretBytes) {
			return rec, nil
		}
		text := string(rec.Payload)
		for _, sec := range secrets {
			text = strings.ReplaceAll(text, sec, "[REDACTED]")
		}
		rec.Payload = []byte(text)
		return rec, nil
	}
}

func payloadContainsAnySecret(payload []byte, secrets [][]byte) bool {
	for _, s := range secrets {
		if bytes.Contains(payload, s) {
			return true
		}
	}
	return false
}

func collectMaterializedSecrets(opts RemoteACPOptions) []string {
	gitAuth := opts.GitAuthHeader
	if gitAuth == "" && opts.Git != nil {
		gitAuth = opts.Git.AuthHeader
	}
	return collectRunSecrets(opts.Node.Model.APIKey, gitAuth, opts.Node.Materialize)
}

func collectRunSecrets(modelAPIKey, gitAuthHeader string, mat *NodeMaterializationSpec) []string {
	seen := make(map[string]struct{})
	add := func(v string) {
		if t := strings.TrimSpace(v); len(t) >= 6 {
			seen[t] = struct{}{}
		}
	}
	add(modelAPIKey)
	addAuthHeaderSecret(gitAuthHeader, add)
	addMaterializedSpecSecrets(mat, add)
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func addMaterializedSpecSecrets(mat *NodeMaterializationSpec, add func(string)) {
	if mat == nil {
		return
	}
	for _, pkg := range mat.Packages {
		add(pkg.DownloadToken)
	}
	for _, srv := range mat.MCPServers {
		for _, v := range srv.Headers {
			addAuthHeaderSecret(v, add)
		}
	}
	for _, lark := range mat.LarkCLI {
		add(lark.Token)
	}
	for _, cred := range mat.GitCredentials {
		for _, v := range cred.RedactionValues() {
			add(v)
		}
	}
	if mat.PlatformCLI != nil {
		add(mat.PlatformCLI.Token)
	}
}

func addAuthHeaderSecret(val string, add func(string)) {
	add(val)
	scheme, credential, found := strings.Cut(strings.TrimSpace(val), " ")
	if !found {
		return
	}
	switch strings.ToLower(scheme) {
	case "bearer":
		add(credential)
	case "basic":
		add(credential)
		decoded, err := base64.StdEncoding.DecodeString(credential)
		if err != nil {
			return
		}
		if _, password, ok := strings.Cut(string(decoded), ":"); ok {
			add(password)
		}
	}
}
