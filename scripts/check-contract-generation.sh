#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
go_bin="$(go env GOBIN)"
if [[ -z "$go_bin" ]]; then
  go_bin="$(go env GOPATH)/bin"
fi
buf_bin="${BUF_BIN:-$go_bin/buf}"
protoc_gen_go="$go_bin/protoc-gen-go"
protoc_gen_go_grpc="$go_bin/protoc-gen-go-grpc"
expected_version="$(sed -e 's/^v//' "$repo_root/tools/buf.version")"
expected_go_version="$(sed -e 's/^v//' "$repo_root/tools/protoc-gen-go.version")"
expected_go_grpc_version="$(sed -e 's/^v//' "$repo_root/tools/protoc-gen-go-grpc.version")"

if [[ ! -x "$buf_bin" ]]; then
  echo "buf is required at $buf_bin; run 'make tools'" >&2
  exit 1
fi
if [[ "$($buf_bin --version)" != "$expected_version" ]]; then
  echo "buf version $expected_version is required; found $($buf_bin --version)" >&2
  exit 1
fi
if [[ ! -x "$protoc_gen_go" || "$($protoc_gen_go --version)" != "protoc-gen-go v$expected_go_version" ]]; then
  echo "protoc-gen-go v$expected_go_version is required; run 'make tools'" >&2
  exit 1
fi
if [[ ! -x "$protoc_gen_go_grpc" || "$($protoc_gen_go_grpc --version)" != "protoc-gen-go-grpc $expected_go_grpc_version" ]]; then
  echo "protoc-gen-go-grpc $expected_go_grpc_version is required; run 'make tools'" >&2
  exit 1
fi

# 在独立目录生成，检查不能修改调用者工作区或吞掉未跟踪生成文件。
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/contracts"
cp "$repo_root/buf.yaml" "$repo_root/buf.gen.yaml" "$fixture/"
cp -R "$repo_root/contracts/proto" "$fixture/contracts/proto"
(cd "$fixture" && PATH="$go_bin:$PATH" "$buf_bin" generate)

if ! diff -ru "$repo_root/contracts/gen" "$fixture/contracts/gen"; then
  echo "generated Contract code is stale; run 'make proto-generate' and review the result" >&2
  exit 1
fi
