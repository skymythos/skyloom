package desktop

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/desktop"
)

// TestServeCommandWiresFlagsAndWriters 验证命令适配层把参数、context 与 I/O 交给领域函数。
func TestServeCommandWiresFlagsAndWriters(t *testing.T) {
	var captured desktop.Options
	var capturedContext context.Context
	command := newCommand(func(ctx context.Context, options desktop.Options) error {
		capturedContext = ctx
		captured = options
		_, err := options.Stdout.Write([]byte(desktop.ReadyMarker + "\n"))
		return err
	})
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&out)
	command.SetArgs([]string{"serve", "--display", ":88", "--port", "16080", "--vnc-port", "15900"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if capturedContext == nil {
		t.Fatal("未传递 context")
	}
	if captured.Display != ":88" || captured.Port != 16080 || captured.VNCPort != 15900 {
		t.Fatalf("参数未透传: %+v", captured)
	}
	if captured.Stderr == nil || !strings.Contains(out.String(), desktop.ReadyMarker) {
		t.Fatalf("输出未连接到命令 stdout/stderr: %q", out.String())
	}
}

// TestHelpAndInvalidArgumentsDoNotServe 验证帮助、未知参数和多余位置参数都不会启动服务。
func TestHelpAndInvalidArgumentsDoNotServe(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"serve", "--help"}, {"serve", "unexpected"}, {"serve", "--unknown"}, {"serve", "--port", "bad"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			served := false
			command := newCommand(func(context.Context, desktop.Options) error {
				served = true
				return nil
			})
			var out bytes.Buffer
			command.SetOut(&out)
			command.SetErr(&out)
			command.SetArgs(args)
			err := command.Execute()
			if served {
				t.Fatal("非法调用启动了 desktop 服务")
			}
			if args[0] == "serve" && len(args) == 2 && args[1] == "--help" {
				if err != nil || !strings.Contains(out.String(), "--vnc-port") {
					t.Fatalf("serve help: %v, %s", err, out.String())
				}
			}
		})
	}
}

// TestServeFailsFastWithoutDisplay 用真实 Serve 验证缺少 X display 时返回明确错误且不挂起。
func TestServeFailsFastWithoutDisplay(t *testing.T) {
	if _, err := os.Stat("/tmp/.X11-unix/X198"); err == nil {
		t.Skip("本机存在 :198 display，改用其他 display 会失去确定性")
	}
	command := NewCommand()
	var out, errOut bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&errOut)
	command.SetArgs([]string{"serve", "--display", ":198"})
	err := command.Execute()
	if err == nil {
		t.Fatal("缺少 X display 时不应成功")
	}
	if !strings.Contains(err.Error(), "有头模式") {
		t.Fatalf("错误应引导先开启有头模式: %v", err)
	}
	if strings.Contains(out.String(), desktop.ReadyMarker) {
		t.Fatal("未就绪时不应输出就绪标记")
	}
}

// TestDefaultOptions 固定 CLI 默认值，避免默认端口或 display 漂移。
func TestDefaultOptions(t *testing.T) {
	command := NewCommand()
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&out)
	command.SetArgs([]string{"serve", "--help"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{":99", "6080", "5900"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("默认值 %s 未出现在帮助中: %s", want, out.String())
		}
	}
}
