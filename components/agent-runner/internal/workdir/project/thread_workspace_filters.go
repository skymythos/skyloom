package project

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

func threadFilterOverrides(parent context.Context, directory string) ([]string, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	command, err := threadGitCommand(ctx, directory, "config", "--null", "--name-only", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`)
	if err != nil {
		return nil, err
	}
	var output limitedRepositoryOutput
	command.Stdout = &output
	err = command.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil || output.overflow {
		return nil, errors.Join(errRepositoryReadRestricted, err)
	}
	return parseThreadFilterOverrides(output.String())
}

func parseThreadFilterOverrides(output string) ([]string, error) {
	var overrides []string
	for key := range strings.SplitSeq(output, "\x00") {
		if key == "" {
			continue
		}
		if !validThreadFilterKey(key) {
			return nil, errRepositoryReadRestricted
		}
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		overrides = append(overrides, "-c", key+"="+value)
	}
	return overrides, nil
}
