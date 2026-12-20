.PHONY: tools proto-tools generate proto-format proto-lint proto-generate proto-check openapi-lint openapi-bundle openapi-go-generate openapi-generate openapi-check check-boundaries quality-tools quality-mutation formal-tools formal-lean-tools formal-smoke install-git-hooks worktree-init check test test-postgres build verify verify-heavy run-local run-api deploy-local deploy-agents-e2e e2e-agents-smoke e2e-agents clean

ALL_GO_MODULES := contracts libraries components/agent-runner components/sandbox/agent-sandbox components/sandbox-gateway components/gateway components/helpers components/lark-mcp components/control-plane components/mcp-gateway
GO_MODULES := $(foreach m,$(ALL_GO_MODULES),$(if $(wildcard $(m)/go.mod),$(m)))

BUF_VERSION = $(shell sed -e 's/^v//' tools/buf.version)
# golangci-lint 的 Go 版本必须不低于被检查模块的目标版本，否则报 can't load config，所以沿用 go.mod 的 toolchain。
GO_TOOLCHAIN = $(or $(shell sed -n 's/^toolchain //p' go.mod),auto)
# 仅纯 Python 依赖检查目标无需提前执行 go env 注入 PATH，保持 pre-push 首步毫秒级启动。
ifeq ($(filter-out check-quality-python quality-python,$(MAKECMDGOALS)),)
ifneq ($(MAKECMDGOALS),)
GO_BIN =
endif
endif
ifndef GO_BIN
GO_BIN := $(shell bin="$$(go env GOBIN)"; if test -z "$$bin"; then bin="$$(go env GOPATH)/bin"; fi; printf '%s' "$$bin")
export PATH := $(GO_BIN):$(PATH)
endif
BUF = $(GO_BIN)/buf
PROTOC_GEN_GO_VERSION = $(shell sed -e 's/^v//' tools/protoc-gen-go.version)
PROTOC_GEN_GO_GRPC_VERSION = $(shell sed -e 's/^v//' tools/protoc-gen-go-grpc.version)
OAPI_CODEGEN_VERSION = $(shell sed -e 's/^v//' tools/oapi-codegen.version)
OAPI_CODEGEN = $(GO_BIN)/oapi-codegen

tools: proto-tools
	go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v$(OAPI_CODEGEN_VERSION)

proto-tools:
	go install github.com/bufbuild/buf/cmd/buf@v$(BUF_VERSION)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v$(PROTOC_GEN_GO_VERSION)
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v$(PROTOC_GEN_GO_GRPC_VERSION)

generate:
	$(MAKE) proto-generate openapi-generate

proto-format:
	$(BUF) format -w

proto-lint:
	@test "$$($(BUF) --version)" = "$(BUF_VERSION)" || (echo "buf $(BUF_VERSION) is required; run 'make tools'" >&2; exit 1)
	$(BUF) lint

proto-generate: proto-lint
	$(BUF) generate

proto-check: proto-lint
	$(BUF) format -d --exit-code
	BUF_BIN=$(BUF) ./scripts/check-contract-generation.sh
	BUF_BIN=$(BUF) python3 scripts/check-contract-generation_test.py
	cd contracts && GOWORK=off go test ./...

openapi-lint:
	pnpm run api:lint

openapi-bundle: openapi-lint
	pnpm run api:bundle

openapi-go-generate: openapi-bundle
	@test -x "$(OAPI_CODEGEN)" || (echo "oapi-codegen is required at $(OAPI_CODEGEN); run 'make tools'" >&2; exit 1)
	@"$(OAPI_CODEGEN)" --version | grep -Fq "v$(OAPI_CODEGEN_VERSION)" || (echo "oapi-codegen v$(OAPI_CODEGEN_VERSION) is required; run 'make tools'" >&2; exit 1)
	$(OAPI_CODEGEN) --config api/openapi/oapi-codegen.yaml api/openapi/bundle/openapi.yaml
	python3 scripts/generate-http-operation-ids.py
	python3 scripts/generate-platform-operation-catalog.py

openapi-generate: openapi-go-generate
	pnpm run api:generate:web

openapi-check:
	./scripts/check-openapi-generation.sh

QUALITY_PYTHON_ENV = $(shell git rev-parse --path-format=absolute --git-common-dir)/quality-python
QUALITY_PYTHON_REQUIREMENTS := scripts/quality/requirements.txt

.PHONY: quality-python check-quality-python check-quality-gates
quality-python:
	python3 -m venv "$(QUALITY_PYTHON_ENV)"
	"$(QUALITY_PYTHON_ENV)/bin/python" -m pip install -r "$(QUALITY_PYTHON_REQUIREMENTS)"

check-quality-python:
	@version=$$("$(QUALITY_PYTHON_ENV)/bin/python" -c 'import yaml; print(yaml.__version__)' 2>/dev/null) && \
	grep -qxF "PyYAML==$$version" "$(QUALITY_PYTHON_REQUIREMENTS)" || { \
		echo '门禁缺少清单指定的 PyYAML，请运行 make quality-python。' >&2; \
		exit 1; \
	}

# 测试会创建独立 Git 仓库，不能继承 pre-push 指向当前仓库的环境。
check-quality-gates: check-quality-python
	@set -e; \
	export PATH="$(QUALITY_PYTHON_ENV)/bin:$$PATH"; \
	for git_variable in $$(git rev-parse --local-env-vars); do unset "$$git_variable"; done; \
	python3 scripts/quality/run-gate-tests.py

.PHONY: reachability-report check-reachability
reachability-report:
	python3 scripts/quality/reachability.py report

check-reachability:
	python3 scripts/quality/reachability.py check

check-boundaries:
	node --test libraries/harness/agentruntime/npm/patches/claude-context_test.cjs
	$(MAKE) check-quality-gates
	python3 scripts/check-provider-boundaries.py
	python3 scripts/check-provider-boundaries_test.py
	python3 scripts/merge-gate_test.py
	python3 scripts/check-fusion-naming.py
	python3 scripts/check-fusion-naming_test.py
	python3 scripts/check-http-api-migration-matrix_test.py
	./scripts/check-component-boundaries.sh
	./scripts/check-component-boundaries_test.sh
	./deploy/images/check-runtime-base-image_test.sh
	./deploy/images/build-release_test.sh
	./deploy/images/build-runtime-overlay_test.sh
	./deploy/images/build-network_test.sh
	./deploy/images/smoke-development-environment-image_test.sh
	./deploy/prerequisites/openkruise-agents/install-openkruise-agents_test.sh

# quality-tools 准备门禁的 Python 依赖并安装 tools/*.version 指定的 Go 工具。
quality-tools: quality-python
	GOTOOLCHAIN=$(GO_TOOLCHAIN) GOWORK=off go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$$(cat tools/golangci-lint.version)
	GOWORK=off go install github.com/evilmartians/lefthook/v2@$$(cat tools/lefthook.version)
	GOWORK=off go install golang.org/x/vuln/cmd/govulncheck@$$(cat tools/govulncheck.version)
	GOWORK=off go install golang.org/x/tools/cmd/deadcode@$$(cat tools/deadcode.version)
	GOWORK=off go install github.com/go-gremlins/gremlins/cmd/gremlins@$$(cat tools/gremlins.version)

# install-git-hooks 用 lefthook 安装 lefthook.yml 中的 git hook，清除旧门禁设置的 core.hooksPath 与遗留无效 hook。只修改本仓库的 git 配置。
install-git-hooks:
	-git config --unset core.hooksPath
	-git config --worktree --unset core.hooksPath
	@set -eu; \
	expected="$$(sed -e 's/^v//' tools/lefthook.version)"; \
	git_common="$$(git rev-parse --path-format=absolute --git-common-dir)"; \
	git_dir="$$(git rev-parse --absolute-git-dir)"; \
	gopath_bin="$$(go env GOPATH 2>/dev/null | awk -F: '{print $$1}')/bin"; \
	gobin="$$(go env GOBIN 2>/dev/null || true)"; \
	found=""; \
	for cand in "$$(command -v lefthook 2>/dev/null || true)" "$$git_common/tools/bin/lefthook" "$$git_dir/tools/bin/lefthook" "$${gobin:+$$gobin/lefthook}" "$$gopath_bin/lefthook" "$$HOME/go/bin/lefthook"; do \
		[ -n "$$cand" ] && [ -x "$$cand" ] || continue; \
		if [ -z "$$found" ]; then found="$$cand"; fi; \
		ver="$$( "$$cand" version 2>/dev/null | head -n 1 | tr -d 'v\r' )"; \
		if [ "$$ver" = "$$expected" ]; then found="$$cand"; break; fi; \
	done; \
	if [ -z "$$found" ]; then \
		echo "未找到 lefthook（期望 v$$expected）。请安装到 $$git_common/tools/bin 或运行 make quality-tools。" >&2; \
		exit 1; \
	fi; \
	"$$found" install; \
	for stale in pre-commit post-checkout post-merge; do \
		hook="$$git_common/hooks/$$stale"; \
		if [ -f "$$hook" ] && grep -qE 'Generated by lefthook|call_lefthook' "$$hook" 2>/dev/null; then \
			rm -f "$$hook"; \
		fi; \
	done

# worktree-init 初始化新 git worktree：复用共享 quality-python 与 pre-push hook，离线 CoW 安装独立 node_modules。
worktree-init:
	@$(MAKE) check-quality-python >/dev/null 2>&1 || $(MAKE) quality-python
	@pnpm install --offline --frozen-lockfile || pnpm install --frozen-lockfile --prefer-offline
	@git_common="$$(git rev-parse --path-format=absolute --git-common-dir)"; \
	if [ ! -x "$$git_common/hooks/pre-push" ]; then $(MAKE) install-git-hooks; fi

# formal-tools 通过 mise 隔离初始化锁定 SHA-256 的 tla2tools.jar 与 Java，不污染全局配置。
formal-tools:
	scripts/formal/scripts/init_mise_tla.sh

# formal-lean-tools 通过 mise 隔离初始化固定版本 Lean 4，不污染全局配置。
formal-lean-tools:
	scripts/formal/scripts/init_mise_lean.sh

# formal-smoke 运行 TLA+/TLC 与 Lean 4 双引擎单测与冒烟验证。
formal-smoke: formal-tools formal-lean-tools
	python3 scripts/formal/scripts/run_tlc_test.py
	python3 scripts/formal/scripts/run_lean_test.py

# quality-mutation 对内核包运行变异测试。CI 每晚运行一次。
quality-mutation:
	scripts/quality/mutation.sh "$${TMPDIR:-/tmp}/fusion-mutation"

check:
	@for module in $(GO_MODULES); do echo "go vet $$module"; (cd $$module && GOWORK=off go vet ./...) || exit 1; done
	pnpm check:web

test:
	python3 scripts/local-verify/seed_test.py
	python3 scripts/local-verify/accept/flows_test.py
	python3 -m unittest discover -s deploy/images/ministack -p 'test_*.py'
	python3 deploy/tests/test-legacy-deployment-check.py
	python3 deploy/tests/test-capability-materializer-deployment-check.py
	python3 deploy/tests/test-automation-dispatch.py
	python3 deploy/helm/test-chart.py
	python3 deploy/helm/test-retired-account-login.py
	python3 deploy/helm/test-maas-integration.py
	python3 deploy/helm/test-existing-claims.py
	python3 deploy/helm/test-node-local.py
	python3 deploy/helm/test-aliyun-cost-profile.py
	python3 deploy/helm/test-aliyun-suite.py
	./deploy/aliyun/build-arm64-images_test.sh
	./deploy/aliyun/install-gvisor-ack_test.sh
	./deploy/aliyun/install-openkruise-single_test.sh
	./deploy/aliyun/sync-thirdparty-acr_test.sh
	python3 deploy/helm/test-deploy-local.py
	python3 deploy/helm/test-deploy-agents-e2e.py
	python3 deploy/tests/test-agents-e2e-helpers.py
	python3 deploy/tests/test-agents-e2e-brief.py
	python3 deploy/tests/test-agents-e2e-fake-lark.py
	python3 deploy/tests/test-agents-e2e-fake-llm.py
	python3 deploy/tests/test-agents-e2e-flow-api.py
	python3 deploy/tests/test-agents-e2e-refs.py
	python3 deploy/tests/test-seed-flow.py
	python3 deploy/helm/test-aliyun-nas.py
	python3 deploy/helm/test-embedding-seed.py
	python3 deploy/helm/test-lightrag-rotation.py
	@for module in $(GO_MODULES); do echo "go test $$module"; (cd $$module && GOWORK=off go test ./...) || exit 1; done
	pnpm test:web

# test-postgres runs the Postgres-gated integration tests under
# components/control-plane (see internal/testsupport/pgtest) with a real
# database available.
#
# If FUSION_TEST_DATABASE_URL (or the legacy TEST_COWORK_DATABASE_URL /
# FUSION_TEST_POSTGRES_DSN) is already set in the environment - e.g. in CI,
# pointed at a postgres:16 service container - it is used as-is. Otherwise a
# throwaway postgres:16 docker container is started, FUSION_TEST_DATABASE_URL
# is exported to point at it for the duration of this recipe, and the
# container is torn down on exit via a trap.
#
# No -run filter is used: gated test names don't share one clean naming
# convention (TestPostgres*, TestQuality*, TestSaveRoutineSubscription*, ...),
# so filtering by name would silently miss coverage. Every test in the module
# runs; the ones gated on Postgres actually execute here instead of skipping,
# and everything else just passes as normal. Default `go test` parallelism is
# used (no -p 1): internal/channel/conversation, internal/bot/chat,
# internal/identity, internal/knowledge, internal/model/gateway and
# internal/asset/library all used to bootstrap identical hardcoded
# org/user fixtures and collided when run together against one shared
# database; they now call pgtest.Isolated(t) and get a fresh database per
# test.
test-postgres:
	python3 deploy/helm/test-runtime-catalog-sync.py
	@bash -eu -o pipefail -c '\
	if [ -n "$${FUSION_TEST_DATABASE_URL:-}" ] || [ -n "$${TEST_COWORK_DATABASE_URL:-}" ] || [ -n "$${FUSION_TEST_POSTGRES_DSN:-}" ]; then \
		echo "test-postgres: using externally configured Postgres DSN"; \
	else \
		container="fusion-test-postgres-$$$$"; \
		port=$$(( (RANDOM % 20000) + 20000 )); \
		echo "test-postgres: starting throwaway postgres:16 container $$container on port $$port"; \
		docker run -d --rm --name "$$container" -e POSTGRES_PASSWORD=postgres -p "$$port:5432" postgres:16 >/dev/null; \
		trap "docker rm -f $$container >/dev/null 2>&1 || true" EXIT; \
		echo "test-postgres: waiting for postgres to become ready..."; \
		tries=0; \
		until docker exec "$$container" pg_isready -U postgres >/dev/null 2>&1; do \
			tries=$$((tries + 1)); \
			if [ "$$tries" -ge 60 ]; then echo "test-postgres: postgres did not become ready in time" >&2; exit 1; fi; \
			sleep 1; \
		done; \
		export FUSION_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:$$port/postgres?sslmode=disable"; \
	fi; \
	echo "test-postgres: running go test (components/control-plane)"; \
	logfile=$$(mktemp); \
	status=0; \
	(cd components/control-plane && GOWORK=off go test ./... -v -count=1) > "$$logfile" 2>&1 || status=$$?; \
	pass=$$(grep -c "^--- PASS" "$$logfile" || true); \
	skip=$$(grep -c "^--- SKIP" "$$logfile" || true); \
	fail=$$(grep -c "^--- FAIL" "$$logfile" || true); \
	echo "test-postgres: summary: $$pass passed, $$skip skipped, $$fail failed (go test exit=$$status)"; \
	if [ "$$fail" -ne 0 ] || [ "$$status" -ne 0 ]; then grep -E "^(--- FAIL|FAIL)" "$$logfile" || true; tail -n 200 "$$logfile"; fi; \
	rm -f "$$logfile"; \
	exit "$$status" \
	'

build:
	pnpm build:web
	@for module in $(GO_MODULES); do echo "go build $$module"; (cd $$module && GOWORK=off go build ./...) || exit 1; done
	mkdir -p bin
	cd components/control-plane && GOWORK=off go build -o ../../bin/fusion-control-plane ./cmd/control-plane
	cd components/control-plane && GOWORK=off go build -o ../../bin/fusion-migrate-conversations ./cmd/fusion-migrate-conversations
	cd components/sandbox-gateway && GOWORK=off go build -o ../../bin/fusion-sandbox-gateway ./cmd/sandbox-gateway
	@if [ -d components/gateway ]; then cd components/gateway && GOWORK=off go build -o ../../bin/fusion-gateway ./cmd/fusion-gateway; fi

verify: proto-check openapi-check check-boundaries generate check test build

# 显式重型验证（高危改动或需要本地深检时按需运行；常规推送不触发）。
verify-heavy:
	./scripts/quality/verify-heavy.sh all

run-local:
	pnpm build:web
	cd components/control-plane && GOWORK=off go run ./cmd/control-plane -runtime-dir=$(CURDIR)/.fusion -web-dir=$(CURDIR)/components/console/web/dist -coding-driver=kubernetes

run-api:
	cd components/control-plane && GOWORK=off go run ./cmd/control-plane -web-dir $(CURDIR)/components/console/web/dist

deploy-local:
	./deploy/helm/deploy-local.sh

# deploy-agents-e2e 在 OrbStack 上安装 Fusion Agents e2e 环境。默认读取 ~/Downloads/apigo-key。
deploy-agents-e2e:
	./deploy/helm/deploy-agents-e2e.sh

# e2e-agents-smoke 在 deploy-agents-e2e 安装的环境上用真实模型跑单节点冒烟。不属于 make test。
e2e-agents-smoke:
	python3 deploy/tests/agents_e2e/smoke.py

# e2e-agents 在同一环境上用真实模型运行全部场景，输出每个场景的 runId 和耗时。不属于 make test。
# 场景分线并行运行，E2E_PARALLEL 设置线数（默认 4，设为 1 时全部串行）。
# 用 E2E_SCENARIOS 只运行部分场景，例如 make e2e-agents E2E_SCENARIOS="manual trial"。
# rerun 和 artifacts 读取 manual 的结果，选择它们时脚本自动加入 manual。
e2e-agents:
	python3 deploy/tests/agents_e2e/run.py $(E2E_SCENARIOS)

clean:
	@for module in $(GO_MODULES); do (cd $$module && GOWORK=off go clean) || exit 1; done
	rm -rf bin components/console/web/dist .fusion
