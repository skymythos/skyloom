package managed

import (
	"bytes"
	"context"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func stagePlatformCLIAccess(access *PlatformCLIAccess, envs map[string]string) {
	if access == nil {
		return
	}
	endpoint := strings.TrimSpace(access.Endpoint)
	token := strings.TrimSpace(access.Token)
	if endpoint == "" || token == "" {
		return
	}
	envs["SKYMYTHOS_CLI_ENDPOINT"] = endpoint
	envs["SKYMYTHOS_CLI_TOKEN"] = token
}

func stageManagedSystemSkills(
	ctx context.Context,
	opts RemoteACPOptions,
	configDir string,
	envs map[string]string,
) error {
	if opts.Client == nil || strings.TrimSpace(configDir) == "" {
		return nil
	}
	runtimeID := firstNonEmpty(opts.Node.RuntimeID, opts.Node.Model.RuntimeID)
	def, ok := agentruntime.Get(runtimeID)
	if !ok {
		return nil
	}
	if err := writeManagedSkillBundles(ctx, opts, configDir); err != nil {
		return err
	}
	if err := writeManagedInstructionFile(ctx, opts, configDir, def.InstructionFile); err != nil {
		return err
	}
	if def.HomeEnv != "" && strings.TrimSpace(envs[def.HomeEnv]) == "" {
		envs[def.HomeEnv] = configDir
	}
	return nil
}

func writeManagedSkillBundles(ctx context.Context, opts RemoteACPOptions, configDir string) error {
	for _, bundle := range systemskills.DefaultBundles() {
		for _, file := range bundle.Files {
			dest := path.Join(configDir, "skills", bundle.Name, file.Path)
			if err := opts.Client.WriteFile(ctx, opts.Target, dest, "", bytes.NewReader(file.Content)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeManagedInstructionFile(ctx context.Context, opts RemoteACPOptions, configDir, instructionFile string) error {
	if instructionFile == "" {
		return nil
	}
	return opts.Client.WriteFile(ctx, opts.Target, path.Join(configDir, instructionFile), "", strings.NewReader(systemskills.Instructions))
}
