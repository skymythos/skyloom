#!/usr/bin/env bash
# Regression test for deploy/tools/release-minikube.sh (--help, --check-only, and zero-backup guard).
set -euo pipefail

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
script="$script_dir/../../deploy/tools/release-minikube.sh"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

# 1. --help prints usage cleanly.
out=$(bash "$script" --help)
[[ "$out" == *"Usage: deploy/tools/release-minikube.sh"* ]] || { echo "missing usage header"; exit 1; }

# 2. --check-only validates fixture installation files and toolchain tag cleanly.
cfg="$fixture/minikube-ubuntu"
mkdir -p "$cfg/tls" "$cfg/scripts"
printf '{}\n' > "$cfg/site.private.json"
printf '{}\n' > "$cfg/component-images.json"
printf '{"images":{"controlPlane":"x","runtime":"y"}}\n' > "$cfg/application-images.json"
printf '{}\n' > "$cfg/maas-secrets.private.json"
printf 'ca\n' > "$cfg/tls/ca.crt"
printf '# script\n' > "$cfg/scripts/import-images.py"
printf '{}\n' > "$cfg/scripts/import-pod.template.json"

out=$(bash "$script" --check-only --config-dir "$cfg")
[[ "$out" == *"release-minikube CHECK_OK"* ]] || { echo "unexpected check-only output: $out"; exit 1; }
[[ "$out" == *"toolchain=fusion-toolchain:tc-"* ]] || { echo "missing toolchain tag: $out"; exit 1; }

# 3. Backup files inside config_dir must be rejected by assert_no_backups.
mkdir -p "$cfg/deployments"
if bash "$script" --check-only --config-dir "$cfg" >/dev/null 2>&1; then
  echo "expected failure when deployments/ backup dir exists" >&2
  exit 1
fi
rmdir "$cfg/deployments"

echo "release-minikube_test: PASS"
