package main

import (
	"errors"
	"fmt"
	"os"
	// 嵌入时区数据库：镜像缺少 zoneinfo 时，TZ 指定的部署时区仍然生效。
	_ "time/tzdata"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/application"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/command"
)

func main() {
	if err := command.Execute(os.Args[1:], command.Entrypoints{Serve: application.Serve, UpgradeDevelopmentEnvironment: application.UpgradeDevelopmentEnvironment}, os.Stdout, os.Stderr); err != nil {
		var startupErr application.StartupError
		if errors.As(err, &startupErr) {
			os.Exit(startupErr.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}
