package browser

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimefeature"
	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
	"github.com/spf13/cobra"
)

// NewCommand 为无页面的 Workflow Sandbox 提供显式的前台浏览器服务。
// browser serve 在 Ctrl-C 或父生命周期取消时释放浏览器，持久安装缓存仍可复用。
// --headed 只在本次启动请求有头模式，省略时沿用 Sandbox 中已保存的模式。
func NewCommand() *cobra.Command {
	root := &cobra.Command{Use: "browser", Short: "管理按需浏览器功能"}
	serve := &cobra.Command{Use: "serve", Short: "按需安装并前台运行浏览器服务", Args: cobra.NoArgs}
	serve.RunE = func(command *cobra.Command, _ []string) error {
		headed, err := command.Flags().GetBool("headed")
		if err != nil {
			return err
		}
		mode := ""
		if headed {
			mode = contract.ModeHeaded
		}
		ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return serveBrowser(ctx, mode, command.ErrOrStderr())
	}
	serve.Flags().Bool("headed", false, "在虚拟显示上运行有头浏览器")
	root.AddCommand(serve)
	return root
}

func featureRoot() (string, error) {
	if value := os.Getenv("FUSION_RUNTIME_FEATURE_ROOT"); value != "" {
		return value, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return runtimefeature.Root(home), nil
}

func serveBrowser(ctx context.Context, mode string, stderr io.Writer) error {
	root, err := featureRoot()
	if err != nil {
		return err
	}
	driver, err := runtimefeature.NewBrowserDriver(root)
	if err != nil {
		return err
	}
	return serveWithDriver(ctx, root, driver, mode, stderr)
}

func serveWithDriver(ctx context.Context, root string, driver runtimefeature.Driver, mode string, stderr io.Writer) (result error) {
	manager, err := runtimefeature.Open(ctx, root, driver)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errors.New("浏览器已由 Sandbox 管理，请通过附加功能页面操作")
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, stopOnExit(manager)); manager.Close() }()
	if err := enable(ctx, manager, mode, stderr); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func stopOnExit(manager *runtimefeature.Manager) error {
	status, err := manager.Status()
	if err != nil {
		return err
	}
	_, err = manager.Apply(contract.Command{Action: "stop", OperationID: fmt.Sprintf("cli-stop-%d", time.Now().UnixNano()), ExpectedRevision: status.Revision})
	return err
}

func enable(ctx context.Context, manager *runtimefeature.Manager, mode string, stderr io.Writer) error {
	status, err := manager.Status()
	if err != nil {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	_, err = manager.Apply(contract.Command{Action: "enable", OperationID: fmt.Sprintf("cli-%x", nonce), ExpectedRevision: status.Revision, Mode: mode})
	if err != nil {
		return err
	}
	return waitRunning(ctx, manager, stderr)
}

func waitRunning(ctx context.Context, manager *runtimefeature.Manager, stderr io.Writer) error {
	wait, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	previous := ""
	for {
		status, err := manager.Status()
		if err != nil {
			return err
		}
		if status.State != previous {
			_, _ = fmt.Fprintf(stderr, "browser: %s\n", status.State)
			previous = status.State
		}
		if status.State == "running" {
			return nil
		}
		if status.State == "failed" {
			return fmt.Errorf("browser: %s", status.ErrorCode)
		}
		select {
		case <-wait.Done():
			return wait.Err()
		case <-ticker.C:
		}
	}
}
