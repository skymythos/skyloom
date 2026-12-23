package skillsync

import (
	"context"
	"encoding/base64"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"os"
	"os/exec"
	"strings"
)

func (r *GitCLIReader) Prepare(ctx context.Context, request GitReadRequest) (GitReadRequest, error) {
	credential, err := r.credentials.ResolveReadOnlySync(ctx, request.Credential)
	if err != nil {
		return GitReadRequest{}, err
	}
	request.Credential.CredentialRevision = credential.CredentialRevision
	request.Credential.ConnectorRevision = credential.Connector.Revision
	return request, nil
}

func (r *GitCLIReader) Authorize(ctx context.Context, request GitReadRequest) error {
	_, err := r.credentials.ResolveReadOnlySync(ctx, request.Credential)
	return err
}

func cleanGitEnvironment() []string {
	values := []string{}
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") && !strings.HasPrefix(value, "FUSION_GIT_SYNC_") {
			values = append(values, value)
		}
	}
	return append(values, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
}

func syncUsername(provider gitconnector.Provider) string {
	if provider == gitconnector.ProviderGitHub {
		return "x-access-token"
	}
	return "oauth2"
}

func redactSyncError(value, secret, username string) string {
	if secret != "" {
		value = strings.ReplaceAll(value, base64.StdEncoding.EncodeToString([]byte(username+":"+secret)), "[redacted]")
		value = strings.ReplaceAll(value, secret, "[redacted]")
	}
	return strings.TrimSpace(value)
}

func newSyncGitCommand(ctx context.Context, arguments []string) *exec.Cmd {
	command := exec.CommandContext(ctx, "git")
	command.Args = append(command.Args, "-c", "credential.helper=", "-c", "http.followRedirects=false", "-c", "core.hooksPath=/dev/null")
	command.Args = append(command.Args, "-c", readOnlyGitHelper)
	command.Args = append(command.Args, arguments...)
	return command
}

// 凭据只通过子进程环境和 stdout 交给 Git，不写入磁盘；store/erase 不产生动作。
const readOnlyGitHelper = `credential.helper=!f() { if test "$1" = get; then printf 'username=%s\npassword=%s\n' "$FUSION_GIT_SYNC_USERNAME" "$FUSION_GIT_SYNC_TOKEN"; fi; }; f`
