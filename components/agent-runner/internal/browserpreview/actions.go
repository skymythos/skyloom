package browserpreview

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

var errBrowserAction = errors.New("browser action failed")

// executeBrowserAction 复用已有 CDP 会话；每次调用只拥有执行脚本，不拥有 Chrome 生命周期。
// 页面正文只通过有界工具结果返回；脚本诊断不进入日志或公共状态。
func executeBrowserAction(ctx context.Context, endpoint string, input sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
	encoded, err := json.Marshal(input)
	if err != nil {
		return sessiontools.BrowserResult{}, ErrInvalid
	}
	command := exec.CommandContext(ctx, "node", "/opt/fusion/browser/actions.mjs")
	command.Env = append(os.Environ(), "FUSION_BROWSER_CDP_ENDPOINT="+endpoint)
	command.Stdin = bytes.NewReader(encoded)
	output := &browserActionOutput{remaining: 4 << 20}
	command.Stdout, command.Stderr = output, io.Discard
	processgroup.ConfigureCancellation(command)
	if err = command.Run(); err != nil {
		if ctx.Err() != nil {
			return sessiontools.BrowserResult{}, ctx.Err()
		}
		return sessiontools.BrowserResult{}, errBrowserAction
	}
	var result sessiontools.BrowserResult
	decoder := json.NewDecoder(&output.Buffer)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil || decoder.Decode(new(any)) != io.EOF || !validBrowserResult(input, result) {
		return sessiontools.BrowserResult{}, errBrowserAction
	}
	return result, nil
}

func validBrowserResult(input sessiontools.BrowserInput, result sessiontools.BrowserResult) bool {
	if !validBrowserMetadata(input, result) {
		return false
	}
	if !input.Screenshot && input.Action != "screenshot" {
		return result.Screenshot == "" && result.MIMEType == ""
	}
	return validBrowserImage(result)
}

func validBrowserMetadata(input sessiontools.BrowserInput, result sessiontools.BrowserResult) bool {
	return result.Action == input.Action && len(result.Snapshot) <= 32768 && len(result.URL) <= 8192 && len(result.Title) <= 2048
}

func validBrowserImage(result sessiontools.BrowserResult) bool {
	if result.MIMEType != "image/png" && result.MIMEType != "image/jpeg" {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(result.Screenshot)
	if err != nil || len(decoded) == 0 || len(decoded) > 2<<20 {
		return false
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(decoded))
	return err == nil && result.MIMEType == "image/"+format && validScreenshotSize(config)
}

func validScreenshotSize(config image.Config) bool {
	return config.Width > 0 && config.Height > 0 && config.Width <= 4096 && config.Height <= 4096
}

type browserActionOutput struct {
	bytes.Buffer
	remaining int
}

func (out *browserActionOutput) Write(value []byte) (int, error) {
	if len(value) > out.remaining {
		return 0, io.ErrShortBuffer
	}
	out.remaining -= len(value)
	return out.Buffer.Write(value)
}
