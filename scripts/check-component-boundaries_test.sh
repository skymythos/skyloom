#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/contracts/proto" "$fixture/components/control-plane/internal/transport/rpc" "$fixture/components/sandbox/agent-sandbox" "$fixture/components/helpers" "$fixture/components/sandbox-gateway" "$fixture/libraries" "$fixture/internal/remotetask" "$fixture/internal/runnerclient" "$fixture/internal/taskcontract" "$fixture/internal/identity"
mkdir -p "$fixture/components/control-plane/cmd/control-plane"
for module_file in contracts/go.mod libraries/go.mod components/control-plane/go.mod components/agent-runner/go.mod components/sandbox/agent-sandbox/go.mod components/helpers/go.mod components/lark-mcp/go.mod components/sandbox-gateway/go.mod components/gateway/go.mod components/mcp-gateway/go.mod; do
  mkdir -p "$fixture/$(dirname "$module_file")"
  printf '%s\n' 'module example.test/fixture' 'go 1.26.0' >"$fixture/$module_file"
done

expect_failure() {
  if REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh" >/dev/null 2>&1; then
    echo "boundary fixture unexpectedly passed: $1" >&2
    exit 1
  fi
}

expect_failure_without_rg() {
  if FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh" >/dev/null 2>&1; then
    echo "boundary fixture unexpectedly passed without rg: $1" >&2
    exit 1
  fi
}

# 每个新增方向都先注入真实 import，确认 rg 与 grep 回退都会阻断，再移除。
while IFS='|' read -r consumer dependency; do
  mkdir -p "$fixture/$consumer"
  printf '%s\n' 'package boundaryfixture' "import _ \"github.com/SkyMythos-ai/fusion-harness/$dependency\"" >"$fixture/$consumer/bad.go"
  expect_failure "$consumer importing $dependency"
  expect_failure_without_rg "$consumer importing $dependency"
  rm "$fixture/$consumer/bad.go"
  REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
done <<'BOUNDARIES'
components/control-plane/internal/execution/dispatch|components/control-plane/internal/bot/task/orchestration
components/control-plane/internal/execution/environment|components/control-plane/internal/transport/httpapi
components/control-plane/internal/userstate|components/control-plane/internal/workspaceexperience
components/control-plane/internal/model/policy|components/control-plane/internal/bootstrap/application
components/control-plane/internal/connector/definition|components/control-plane/internal/transport/httpapi
components/control-plane/internal/sandbox/access|components/control-plane/internal/transport/httpapi
components/control-plane/internal/agents|components/control-plane/internal/bot/chat
components/control-plane/internal/agents|components/control-plane/internal/bot/chat/runtime/sessionmodel
components/control-plane/internal/agentruntime|components/control-plane/internal/bot/chat
components/control-plane/internal/agentruntime/eino|components/control-plane/internal/bot/planning
components/control-plane/internal/bot/planning|components/control-plane/internal/bot/chat
components/control-plane/internal/asset/flow|components/control-plane/internal/bot/planning
components/control-plane/internal/asset/authoring|components/control-plane/internal/bot/chat
components/control-plane/internal/asset/library|components/control-plane/internal/marketplace/discovery
components/control-plane/internal/asset/skill/workspace|components/control-plane/internal/transport/httpapi
components/agent-runner/internal/execution/engine|components/agent-runner/internal/execution/dag
components/agent-runner/internal/execution/engine|components/agent-runner/internal/execution/automation
components/agent-runner/internal/workdir/project|components/agent-runner/internal/command/sandbox
components/agent-runner/internal/agentsession|components/agent-runner/internal/bootstrap/development
components/agent-runner/internal/harness|components/agent-runner/internal/agentsession
components/agent-runner/internal/harness|components/agent-runner/internal/harness/acp
components/agent-runner/internal/harness|contracts/agentbot/v1
components/agent-runner/internal/harness/acp|components/agent-runner/internal/model
components/agent-runner/internal/agentsession|components/agent-runner/internal/agentsession/acp
components/agent-runner/internal/agentsession/port|components/agent-runner/internal/harness/acp
components/agent-runner/internal/agentsession/acp|components/agent-runner/internal/agentsession
components/agent-runner/internal/driver|components/agent-runner/internal/driver/acp
libraries/harness/agentruntime|contracts/runner/v1
components/gateway/internal/ingress|components/gateway/internal/egress
components/gateway/internal/egress|components/gateway/internal/mcp
components/gateway/internal/mcp|components/gateway/internal/imtransport
components/gateway/internal/imtransport|components/gateway/internal/ingress
BOUNDARIES

mkdir -p "$fixture/components/agent-runner/internal/agentsession"
printf '%s\n' 'package agentsession' 'func vendor(id string) bool { return id == "codex" }' >"$fixture/components/agent-runner/internal/agentsession/vendor.go"
expect_failure "business code interpreting a runtime vendor"
expect_failure_without_rg "business code interpreting a runtime vendor"
rm "$fixture/components/agent-runner/internal/agentsession/vendor.go"

for consumer in harness agentsession agentsession/port driver; do
  mkdir -p "$fixture/components/agent-runner/internal/$consumer"
  printf '%s\n' 'package boundaryfixture' 'import _ "github.com/coder/acp-go-sdk"' >"$fixture/components/agent-runner/internal/$consumer/bad.go"
  expect_failure "$consumer importing ACP SDK"
  expect_failure_without_rg "$consumer importing ACP SDK"
  rm "$fixture/components/agent-runner/internal/$consumer/bad.go"
done
printf '%s\n' 'package agentsession' 'var metadata struct { Failure string `json:"jetbrains"` }' >"$fixture/components/agent-runner/internal/agentsession/bad.go"
expect_failure "Bot business decoding ACP failure metadata"
expect_failure_without_rg "Bot business decoding ACP failure metadata"
rm "$fixture/components/agent-runner/internal/agentsession/bad.go"
# 具体适配器可以解码协议和判断厂商，但只能依赖消费方端口。
mkdir -p "$fixture/components/agent-runner/internal/agentsession/acp"
printf '%s\n' 'package acpbot' 'import _ "github.com/coder/acp-go-sdk"' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"' 'func vendor(id string) bool { return id == "codex" }' >"$fixture/components/agent-runner/internal/agentsession/acp/driver.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"

# Source adapters may read their owned domains; the Interaction core and peer
# domains must keep the dependency direction toward ports.
mkdir -p "$fixture/components/control-plane/internal/interaction/source/chat" "$fixture/components/control-plane/internal/interaction"
printf '%s\n' 'package chatsource' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"' >"$fixture/components/control-plane/internal/interaction/source/chat/adapter.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
for dependency in bot/chat agents channel/conversation interaction/source/chat; do
  printf '%s\n' 'package interaction' "import _ \"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/$dependency\"" >"$fixture/components/control-plane/internal/interaction/bad.go"
  expect_failure "Interaction core importing $dependency"
  expect_failure_without_rg "Interaction core importing $dependency"
  rm "$fixture/components/control-plane/internal/interaction/bad.go"
done
for peer in bot agents execution; do
  mkdir -p "$fixture/components/control-plane/internal/$peer"
  printf '%s\n' 'package boundaryfixture' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"' >"$fixture/components/control-plane/internal/$peer/bad.go"
  expect_failure "$peer importing Interaction"
  expect_failure_without_rg "$peer importing Interaction"
  rm "$fixture/components/control-plane/internal/$peer/bad.go"
done

mkdir -p "$fixture/components/agent-runner/internal/agentsession"
printf '%s\n' 'package agentsession' 'const runtime = "cowork"' >"$fixture/components/agent-runner/internal/agentsession/naming.go"
expect_failure "active legacy Runner terminology"
expect_failure_without_rg "active legacy Runner terminology"
rm "$fixture/components/agent-runner/internal/agentsession/naming.go"
for retired in contracts/cowork components/agent-runner/internal/execution/cowork components/agent-runner/internal/transport/cowork components/agent-runner/internal/command/workflow components/agent-runner/internal/execution/automation components/agent-runner/internal/execution/supervisor; do
  mkdir -p "$fixture/$retired"
  printf '%s\n' 'package retired' >"$fixture/$retired/retired.go"
  expect_failure "retired Runner package $retired"
  expect_failure_without_rg "retired Runner package $retired"
  rm "$fixture/$retired/retired.go"
done

# Cobra 可位于命令适配层；标准 flag、内部退出和业务包 Cobra 均须阻断。
mkdir -p "$fixture/components/agent-runner/cmd/example" "$fixture/components/agent-runner/internal/command/example" "$fixture/components/agent-runner/internal/domain/example"
printf '%s\n' 'package main' 'import "github.com/spf13/cobra"' 'func main() { os.Exit(0) }' >"$fixture/components/agent-runner/cmd/example/main.go"
printf '%s\n' 'package example' 'import "github.com/spf13/cobra"' >"$fixture/components/agent-runner/internal/command/example/command.go"
printf '%s\n' 'package example' 'func testExit() { os.Exit(1) }' >"$fixture/components/agent-runner/internal/domain/example/domain_test.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
printf '%s\n' 'package main' 'import "flag"' >"$fixture/components/agent-runner/cmd/example/main.go"
expect_failure "Runner cmd importing standard flag"
expect_failure_without_rg "Runner cmd importing standard flag"
printf '%s\n' 'package main' 'import "github.com/spf13/cobra"' 'func main() { os.Exit(0) }' >"$fixture/components/agent-runner/cmd/example/main.go"
printf '%s\n' 'package example' 'import (' '  stdflag "flag"' ')' >"$fixture/components/agent-runner/internal/domain/example/flag.go"
expect_failure "Runner domain importing aliased standard flag"
expect_failure_without_rg "Runner domain importing aliased standard flag"
rm "$fixture/components/agent-runner/internal/domain/example/flag.go"
printf '%s\n' 'package example' 'func exit() { os.Exit(1) }' >"$fixture/components/agent-runner/internal/command/example/exit.go"
expect_failure "Runner internal command exiting process"
expect_failure_without_rg "Runner internal command exiting process"
rm "$fixture/components/agent-runner/internal/command/example/exit.go"
printf '%s\n' 'package example' 'import "github.com/spf13/cobra"' >"$fixture/components/agent-runner/internal/domain/example/cobra.go"
expect_failure "Runner business package importing Cobra"
expect_failure_without_rg "Runner business package importing Cobra"
rm "$fixture/components/agent-runner/internal/domain/example/cobra.go"
for sandbox_module in agent-sandbox; do
  mkdir -p "$fixture/components/sandbox/$sandbox_module/cmd/example"
  printf '%s\n' 'package main' 'import stdflag "flag"' >"$fixture/components/sandbox/$sandbox_module/cmd/example/main.go"
  expect_failure "$sandbox_module CLI importing standard flag"
  expect_failure_without_rg "$sandbox_module CLI importing standard flag"
  rm "$fixture/components/sandbox/$sandbox_module/cmd/example/main.go"
  printf '%s\n' 'package main' 'import "flag"' >"$fixture/components/sandbox/$sandbox_module/cmd/example/main_test.go"
  REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
  FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
  rm "$fixture/components/sandbox/$sandbox_module/cmd/example/main_test.go"
done
for retired_sandbox in cubesandbox opensandbox; do
  mkdir -p "$fixture/components/sandbox/$retired_sandbox"
  expect_failure "retired external provider $retired_sandbox returns"
  expect_failure_without_rg "retired external provider $retired_sandbox returns"
  rmdir "$fixture/components/sandbox/$retired_sandbox"
done
mkdir -p "$fixture/deploy/prerequisites/opensandbox"
expect_failure "retired opensandbox prerequisite docs return"
expect_failure_without_rg "retired opensandbox prerequisite docs return"
rmdir "$fixture/deploy/prerequisites/opensandbox"
rmdir "$fixture/deploy/prerequisites"
rmdir "$fixture/deploy"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"

for retired in agentcowork agentcoworkmemory agentcoworkgovernance agentcoworkroutine workspaceexperience roleagent agentchannel imbot platformbot sandboxaccess ideaccess sshaccess sshbootstrap projectide executionenvironment runner localworkflow runtime workflow capability skill serverless documentsync toolchain; do
  mkdir -p "$fixture/components/control-plane/internal/$retired"
  printf '%s\n' 'package retired' >"$fixture/components/control-plane/internal/$retired/retired.go"
  expect_failure "retired flat package $retired"
  expect_failure_without_rg "retired flat package $retired"
  rm "$fixture/components/control-plane/internal/$retired/retired.go"
done

for retired in agents/routine bot/identity bot/memory transport/httpapi/agentcowork transport/httpapi/agentcoworkmemory transport/httpapi/agentcoworkgovernance transport/httpapi/agentcoworkroutine; do
  mkdir -p "$fixture/components/control-plane/internal/$retired"
  printf '%s\n' 'package retired' >"$fixture/components/control-plane/internal/$retired/retired.go"
  expect_failure "retired assistant package $retired"
  expect_failure_without_rg "retired assistant package $retired"
  rm "$fixture/components/control-plane/internal/$retired/retired.go"
done

mkdir -p "$fixture/components/control-plane/internal/channel/lark"
printf '%s\n' 'package lark' >"$fixture/components/control-plane/internal/channel/lark/legacy.go"
expect_failure "retired channel/lark source package"
expect_failure_without_rg "retired channel/lark source package"
rm -rf "$fixture/components/control-plane/internal/channel/lark"
printf '%s\n' 'package routine' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/lark"' >"$fixture/components/control-plane/internal/agents/legacy.go"
expect_failure "retired channel/lark import"
expect_failure_without_rg "retired channel/lark import"
rm "$fixture/components/control-plane/internal/agents/legacy.go"

printf '%s\n' 'package fixture' 'func TestSharedDatabase(t *testing.T) { _ = pgtest.DSN(t) }' >"$fixture/components/control-plane/shared_postgres_test.go"
expect_failure "shared PostgreSQL test database"
expect_failure_without_rg "shared PostgreSQL test database"
rm "$fixture/components/control-plane/shared_postgres_test.go"

# 装配根可以选具体 Provider/IM 插件，但不能恢复混合的业务持久化或本地回退。
mkdir -p "$fixture/components/control-plane/internal/bootstrap/application"
printf '%s\n' 'package application' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox"' 'import _ "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins"' >"$fixture/components/control-plane/internal/bootstrap/application/main.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
printf '%s\n' 'const state = "task-routes.json"' >>"$fixture/components/control-plane/internal/bootstrap/application/main.go"
expect_failure "composition restoring local task authority"
expect_failure_without_rg "composition restoring local task authority"
rm "$fixture/components/control-plane/internal/bootstrap/application/main.go"

printf '%s\n' 'syntax = "proto3";' 'import "providerapi/v1/provider.proto";' >"$fixture/contracts/proto/bad.proto"
expect_failure "contract importing legacy Provider Proto"

rm "$fixture/contracts/proto/bad.proto"
printf '%s\n' 'package identity' >"$fixture/internal/identity/legacy.go"
expect_failure "legacy Control Plane package remains after extraction"
rm "$fixture/internal/identity/legacy.go"
mkdir -p "$fixture/components/control-plane/internal/knowledge/legacy"
printf '%s\n' 'package legacy' >"$fixture/components/control-plane/internal/knowledge/legacy/body.go"
expect_failure "legacy Knowledge data plane remains"
rm -rf "$fixture/components/control-plane/internal/knowledge/legacy"
mkdir -p "$fixture/components/control-plane/cmd/control-plane" "$fixture/components/control-plane/internal/bootstrap/application"
# Mem0 替换后，所有记忆文件权威构造点都必须拒绝，含 grep 回退。
printf '%s\n' 'package application' '\tmemoryRepository, err := personalmemory.NewFileRepository(root)' >"$fixture/components/control-plane/internal/bootstrap/application/module_infra_stores.go"
expect_failure "personal memory file authority returns"
expect_failure_without_rg "personal memory file authority returns"
printf '%s\n' 'package application' '\tdistillation, err := distillationconfig.NewFileRepository(root)' >"$fixture/components/control-plane/internal/bootstrap/application/module_infra_stores.go"
expect_failure "memory configuration file authority returns"
expect_failure_without_rg "memory configuration file authority returns"
printf '%s\n' 'package application' '\tmemoryRepository, err := personalmemory.NewMem0Repository(client, records)' >"$fixture/components/control-plane/internal/bootstrap/application/module_infra_stores.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
printf '%s\n' 'package application' '	tasks, err := taskstore.NewFileRepository(root)' >"$fixture/components/control-plane/internal/bootstrap/application/module_tasks.go"
expect_failure "composition root adds another file repository"
expect_failure_without_rg "composition root adds another file repository"
rm -rf "$fixture/components/control-plane/internal/bootstrap"
printf '%s\n' 'package main' 'const state = "task-routes.json"' >"$fixture/components/control-plane/cmd/control-plane/main.go"
expect_failure "Control Plane local Task authority returns"
expect_failure_without_rg "Control Plane local Task authority returns"
rm -rf "$fixture/components/control-plane/cmd"
mkdir -p "$fixture/components/control-plane/internal/sandbox/development"
printf '%s\n' 'package developmentenvironment' 'type Config struct { ResolveRuntime func() }' >"$fixture/components/control-plane/internal/sandbox/development/service.go"
expect_failure "Development Environment resolving Workflow runtime"
expect_failure_without_rg "Development Environment resolving Workflow runtime"
rm -rf "$fixture/components/control-plane/internal/sandbox/development"
mkdir -p "$fixture/deploy/images"
printf '%s\n' 'FROM ${FUSION_TOOLCHAIN_IMAGE} AS runtime' 'COPY fusion-development-environment /app/fusion-development-environment' >"$fixture/Dockerfile"
cp "$repo_root/deploy/images/Dockerfile.toolchain" "$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Runtime image containing Development Environment runtime"
rm "$fixture/Dockerfile"
printf '%s\n' 'FROM node:24-bookworm AS toolchain' 'RUN apt-get install openssh-client && npm install --global @agentclientprotocol/codex-acp@1.2.0' >"$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Toolchain image missing the native Codex runtime contract"
rm -rf "$fixture/deploy"
# Start from valid Dockerfiles so each mutation isolates the content boundary.
reset_image_fixture() {
  mkdir -p "$fixture/deploy/images"
  mkdir -p "$fixture/libraries/harness/agentruntime/npm"
  cp "$repo_root/Dockerfile" "$fixture/Dockerfile"
  cp "$repo_root/deploy/images/Dockerfile.toolchain" "$fixture/deploy/images/Dockerfile.toolchain"
  cp "$repo_root/libraries/harness/agentruntime/npm/package-lock.json" "$fixture/libraries/harness/agentruntime/npm/package-lock.json"
}
reset_image_fixture
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
rm "$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Dockerfile without the toolchain Dockerfile"
reset_image_fixture
sed 's/^FROM \${FUSION_TOOLCHAIN_IMAGE} AS runtime$/FROM fusion-toolchain:latest AS runtime/' "$repo_root/Dockerfile" >"$fixture/Dockerfile"
expect_failure "Runtime not layered on the pinned toolchain image"
sed 's/^FROM \${FUSION_ARTIFACTS} AS artifacts$/FROM built-artifacts AS artifacts/' "$repo_root/Dockerfile" >"$fixture/Dockerfile"
expect_failure "Runtime artifacts bypass the artifacts selector"
sed '/^FROM \${FUSION_TOOLCHAIN_IMAGE} AS runtime$/a\
COPY --from=artifacts /out/fusion-control-plane /app/fusion-control-plane
' "$repo_root/Dockerfile" >"$fixture/Dockerfile"
expect_failure "Runtime inherited platform executable"
sed '/^FROM \${FUSION_TOOLCHAIN_IMAGE} AS runtime$/a\
COPY --from=artifacts /out/web-dist/ /app/web/dist/
' "$repo_root/Dockerfile" >"$fixture/Dockerfile"
expect_failure "Runtime inherited Console assets"
sed '/^FROM control-plane-base AS control-plane$/a\
COPY --from=artifacts /out/fusion-harness /app/fusion-harness
' "$repo_root/Dockerfile" >"$fixture/Dockerfile"
expect_failure "Control Plane image ships the task runtime binary"
cp "$repo_root/Dockerfile" "$fixture/Dockerfile"
printf '%s\n' 'COPY deploy/images/patch-acp-usage-metadata.cjs /x' >>"$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Toolchain Dockerfile reads the build context"
reset_image_fixture
printf '%s\n' 'ADD https://example.invalid/tool.tar.gz /tmp/tool.tar.gz' >>"$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Toolchain Dockerfile downloads without a checksum"
reset_image_fixture
printf '%s\n' 'COPY --from=fusion-control-plane:local /app/fusion-control-plane /app/fusion-control-plane' >>"$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Toolchain image contains a Fusion binary"
reset_image_fixture
printf '%s\n' 'COPY --chown=10001:10001 . /app/repository-seed' >>"$fixture/Dockerfile"
expect_failure "Runtime contains platform source"
rm -rf "$fixture/Dockerfile" "$fixture/deploy"
printf '%s\n' 'package agentsandbox' 'import "os"' 'func save() { _ = os.WriteFile("instances.json", nil, 0600) }' >"$fixture/components/sandbox/agent-sandbox/local_state.go"
expect_failure "Sandbox Provider local instance authority returns"
expect_failure_without_rg "Sandbox Provider local instance authority returns"
rm "$fixture/components/sandbox/agent-sandbox/local_state.go"
printf '%s\n' 'package runner' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/control-plane/cmd/control-plane"' >"$fixture/components/agent-runner/bad.go"
expect_failure "component importing a command"

rm "$fixture/components/agent-runner/bad.go"
mkdir -p "$fixture/components/runner"
printf '%s\n' 'package runner' >"$fixture/components/runner/legacy.go"
expect_failure "legacy generic Runner component directory remains"
rm -rf "$fixture/components/runner"
mkdir -p "$fixture/components/ide-gateway"
printf '%s\n' 'package gateway' >"$fixture/components/ide-gateway/legacy.go"
expect_failure "legacy IDE-specific Gateway component directory remains"
rm -rf "$fixture/components/ide-gateway"
# Git clone 仍需要客户端；服务端依赖、目录和端口不得恢复。
reset_image_fixture
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
sed 's/openssh-client//g' "$repo_root/deploy/images/Dockerfile.toolchain" >"$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "Workflow image missing SSH client for Git"
expect_failure_without_rg "Workflow image missing SSH client for Git"
reset_image_fixture
printf '%s\n' 'RUN apt-get install -y openssh-server && mkdir -p /run/sshd' >>"$fixture/Dockerfile"
expect_failure "SSH server package and runtime directory return"
expect_failure_without_rg "SSH server package and runtime directory return"
reset_image_fixture
printf '%s\n' 'RUN apt-get install -y openssh-server' >>"$fixture/deploy/images/Dockerfile.toolchain"
expect_failure "SSH server package returns in the toolchain image"
reset_image_fixture
printf '%s\n' 'EXPOSE 2222' >>"$fixture/Dockerfile"
expect_failure "native SSH port returns"
expect_failure_without_rg "native SSH port returns"
rm -rf "$fixture/Dockerfile" "$fixture/deploy"
mkdir -p "$fixture/components/ssh-gateway"
printf '%s\n' 'package sshgateway' >"$fixture/components/ssh-gateway/main.go"
expect_failure "retired SSH Gateway component returns"
expect_failure_without_rg "retired SSH Gateway component returns"
rm -rf "$fixture/components/ssh-gateway"

printf '%s\n' 'package rpc' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/legacy/supervisor"' >"$fixture/components/control-plane/internal/transport/rpc/runner_legacy.go"
expect_failure "control plane importing Runner legacy package"
expect_failure_without_rg "control plane importing Runner legacy package"

rm "$fixture/components/control-plane/internal/transport/rpc/runner_legacy.go"
printf '%s\n' 'package remotetask' 'import _ "github.com/SkyMythos-ai/fusion-harness/internal/taskruntime"' >"$fixture/internal/remotetask/bad.go"
expect_failure "control plane importing Runner taskruntime"
expect_failure_without_rg "control plane importing Runner taskruntime"

rm "$fixture/internal/remotetask/bad.go"
printf '%s\n' 'package remotetask' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/contract"' >"$fixture/internal/remotetask/manager.go"
expect_failure "remote task core importing Runner implementation contract"
expect_failure_without_rg "remote task core importing Runner implementation contract"

rm "$fixture/internal/remotetask/manager.go"
printf '%s\n' 'package remotetask' 'import _ "github.com/SkyMythos-ai/fusion-harness/internal/demo"' >"$fixture/internal/remotetask/legacy_adapter.go"
printf '%s\n' 'package runnerclient' 'import _ "github.com/SkyMythos-ai/fusion-harness/internal/dagrun"' >"$fixture/internal/runnerclient/bad.go"
expect_failure "Runner client importing Runner implementation"
expect_failure_without_rg "Runner client importing Runner implementation"

rm "$fixture/internal/runnerclient/bad.go"
printf '%s\n' 'package rpc' 'import _ "github.com/SkyMythos-ai/fusion-harness/internal/demo"' >"$fixture/components/control-plane/internal/transport/rpc/handler.go"
expect_failure "RPC handler importing local Runner engine"
expect_failure_without_rg "RPC handler importing local Runner engine"

rm "$fixture/components/control-plane/internal/transport/rpc/handler.go"
printf '%s\n' 'package rpc' 'import _ "github.com/SkyMythos-ai/fusion-harness/internal/dagrun"' >"$fixture/components/control-plane/internal/transport/rpc/websocket.go"
expect_failure "WebSocket handler importing Runner event model"
expect_failure_without_rg "WebSocket handler importing Runner event model"

rm "$fixture/components/control-plane/internal/transport/rpc/websocket.go"
printf '%s\n' 'package taskcontract' 'import _ "github.com/SkyMythos-ai/fusion-harness/internal/remotetask"' >"$fixture/internal/taskcontract/bad.go"
expect_failure "task contract importing remote supervisor"
expect_failure_without_rg "task contract importing remote supervisor"

rm "$fixture/internal/taskcontract/bad.go"
rm "$fixture/internal/remotetask/legacy_adapter.go"
printf '%s\n' 'package agentsandbox' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/sandbox/providers/kubernetes"' >"$fixture/components/sandbox/agent-sandbox/bad.go"
expect_failure "Agent Sandbox importing the public Kubernetes Provider"
expect_failure_without_rg "Agent Sandbox importing the public Kubernetes Provider"

rm "$fixture/components/sandbox/agent-sandbox/bad.go"
mkdir -p "$fixture/components/sandbox/providers/kubernetes"
expect_failure "retired public Kubernetes Provider returns"
expect_failure_without_rg "retired public Kubernetes Provider returns"
rmdir "$fixture/components/sandbox/providers/kubernetes"
mkdir -p "$fixture/components/sandbox/providers/internal/legacypod"
expect_failure "retired sandbox/providers tree returns"
expect_failure_without_rg "retired sandbox/providers tree returns"
rmdir "$fixture/components/sandbox/providers/internal/legacypod"
rmdir "$fixture/components/sandbox/providers/internal"
rmdir "$fixture/components/sandbox/providers"
mkdir -p "$fixture/components/sandbox/agent-sandbox/internal/legacypod"
expect_failure "retired legacy Pod recovery returns"
expect_failure_without_rg "retired legacy Pod recovery returns"
rmdir "$fixture/components/sandbox/agent-sandbox/internal/legacypod"
rmdir "$fixture/components/sandbox/agent-sandbox/internal"
touch "$fixture/components/sandbox/agent-sandbox/legacy_recovery.go"
expect_failure "retired legacy Pod recovery wrapper returns"
expect_failure_without_rg "retired legacy Pod recovery wrapper returns"
rm "$fixture/components/sandbox/agent-sandbox/legacy_recovery.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
mkdir -p "$fixture/components/control-plane/internal/sandbox/control"
printf '%s\n' 'package sandboxcontrol' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox"' >"$fixture/components/control-plane/internal/sandbox/control/bad.go"
expect_failure "Control Plane internal package importing a built-in Sandbox Provider"
expect_failure_without_rg "Control Plane internal package importing a built-in Sandbox Provider"

rm -rf "$fixture/components/control-plane/internal/sandbox/control"
mkdir -p "$fixture/deploy/kubernetes/agent-sandbox"
expect_failure "legacy Kubernetes deployment tree returns"
rm -rf "$fixture/deploy"
mkdir -p "$fixture/deploy/images"
for retired_overlay in Dockerfile.local-overlay Dockerfile.development-environment-overlay; do
  printf '%s\n' 'FROM fusion-control-plane:local' 'COPY binary /app/binary' >"$fixture/deploy/images/$retired_overlay"
  expect_failure "retired local overlay Dockerfile returns: $retired_overlay"
  rm "$fixture/deploy/images/$retired_overlay"
done
mkdir -p "$fixture/libraries/memory/mem0"
expect_failure "retired Mem0 library returns"
rmdir "$fixture/libraries/memory/mem0"
mkdir -p "$fixture/deploy/mem0"
expect_failure "retired Mem0 deploy tree returns"
rmdir "$fixture/deploy/mem0"
mkdir -p "$fixture/deploy/control-plane"
printf '%s\n' '#!/usr/bin/env python3' >"$fixture/deploy/control-plane/supervisor.py"
expect_failure "retired Mem0 supervisor returns"
rm "$fixture/deploy/control-plane/supervisor.py"
rmdir "$fixture/deploy/control-plane"
rm -rf "$fixture/deploy"
mkdir -p "$fixture/deploy/helm/fusion-harness/ci" "$fixture/deploy/helm/fusion-harness/templates"
printf '%s\n' 'apiVersion: v2' 'name: fusion-harness' 'version: 0.1.0' >"$fixture/deploy/helm/fusion-harness/Chart.yaml"
: >"$fixture/deploy/helm/fusion-harness/ci/test-values.yaml"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
printf '%s\n' '{{ if }}' >"$fixture/deploy/helm/fusion-harness/templates/broken.yaml"
expect_failure "Helm chart with invalid templates"
rm -rf "$fixture/deploy"
mkdir -p "$fixture/deploy/images"
printf '%s\n' '#!/bin/sh' 'if then' >"$fixture/deploy/images/build-local.sh"
expect_failure "image helper with invalid shell syntax"
rm -rf "$fixture/deploy"
mkdir -p "$fixture/protocol/openrpc"
printf '%s\n' '{}' >"$fixture/protocol/openrpc/fusion.json"
expect_failure "retired OpenRPC authority returns"
rm -rf "$fixture/protocol"
mkdir -p "$fixture/ai-artifacts/codeserver-extensions"
printf '%s\n' '{}' >"$fixture/ai-artifacts/codeserver-extensions/manifest.json"
expect_failure "retired VSIX artifact authority returns"
rm -rf "$fixture/ai-artifacts"
mkdir -p "$fixture/contracts/proto/fusion/ide/v1"
printf '%s\n' 'syntax = "proto3";' >"$fixture/contracts/proto/fusion/ide/v1/ide.proto"
expect_failure "retired IDE-specific browser contract returns"
rm -rf "$fixture/contracts/proto/fusion"
# Runner 可以拥有 IDE 宿主，但不能恢复独立组件或退役合同。
mkdir -p "$fixture/components/agent-runner/internal/ide"
printf '%s\n' 'package ide' 'import _ "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"' >"$fixture/components/agent-runner/internal/ide/host.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
printf '%s\n' 'package ide' 'import _ "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/ide/v1"' >"$fixture/components/agent-runner/internal/ide/legacy.go"
expect_failure "Runner IDE host importing retired IDE contract"
expect_failure_without_rg "Runner IDE host importing retired IDE contract"
rm "$fixture/components/agent-runner/internal/ide/legacy.go"
for retired_component in agent-ide pi-acp; do
  mkdir -p "$fixture/components/$retired_component"
  expect_failure "Runner-owned implementation restored as $retired_component component"
  rmdir "$fixture/components/$retired_component"
  printf '%s\n' "COPY components/$retired_component/src /opt/fusion/runtime" >"$fixture/components/agent-runner/Dockerfile.ide"
  expect_failure "IDE Dockerfile copying the retired $retired_component source"
  expect_failure_without_rg "IDE Dockerfile copying the retired $retired_component source"
  rm "$fixture/components/agent-runner/Dockerfile.ide"
done
printf '%s\n' 'RUN code-server --install-extension fixture' >"$fixture/components/agent-runner/Dockerfile.ide"
expect_failure "Runner IDE image installing a packaged extension"
rm "$fixture/components/agent-runner/Dockerfile.ide"
mkdir -p "$fixture/components/agent-runner/internal/terminal"
printf '%s\n' 'package terminal' >"$fixture/components/agent-runner/internal/terminal/runtime.go"
expect_failure "retired standalone Runner terminal package returns"
rm -rf "$fixture/components/agent-runner/internal/terminal"
mkdir -p "$fixture/components/sandbox/legacy/providerapi/v2"
printf '%s\n' 'package providerv2' >"$fixture/components/sandbox/legacy/providerapi/v2/provider.go"
expect_failure "unannounced Sandbox V2 contract returns"
rm -rf "$fixture/components/sandbox/legacy/providerapi/v2"
printf '%s\n' 'package shared' 'import _ "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"' >"$fixture/libraries/bad.go"
expect_failure "library importing a deployable component"
expect_failure_without_rg "library importing a deployable component"
rm "$fixture/libraries/bad.go"
printf '%s\n' 'package runner' 'import _ "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"' >"$fixture/components/agent-runner/good.go"
printf '%s\n' 'package rpc' 'import _ "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"' >"$fixture/components/control-plane/internal/transport/rpc/sandbox_access.go"
mkdir -p "$fixture/components/control-plane/internal/sample"
printf '%s\n' 'package sample' 'import "os"' 'func bad() { os.Exit(1) }' >"$fixture/components/control-plane/internal/sample/bad_exit.go"
expect_failure "control-plane internal calling os.Exit"
rm "$fixture/components/control-plane/internal/sample/bad_exit.go"
printf '%s\n' 'package sample' 'import "flag"' 'var _ = flag.CommandLine' >"$fixture/components/control-plane/internal/sample/bad_flag.go"
expect_failure "control-plane internal importing standard flag package"
rm -rf "$fixture/components/control-plane/internal/sample"
printf '%s\n' 'package shared' 'import "os"' 'func bad() { os.Exit(1) }' >"$fixture/libraries/bad_exit.go"
expect_failure "library calling os.Exit"
rm "$fixture/libraries/bad_exit.go"
REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
FUSION_DISABLE_RG=1 REPO_ROOT="$fixture" "$repo_root/scripts/check-component-boundaries.sh"
