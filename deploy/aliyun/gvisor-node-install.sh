#!/usr/bin/env sh
# 节点侧 gVisor (runsc + containerd-shim-runsc-v1 + gvisor-bin) 幂等安装与 containerd CRI 注册脚本。
# 由 kube-system 的 fusion-gvisor-installer DaemonSet 调用，不覆盖非本方案管理的已有 runsc。
set -eu

EXPECTED_VERSION=${FUSION_GVISOR_VERSION:-20260803.0}
PAYLOAD_DIR=${FUSION_GVISOR_PAYLOAD:-/payload/gvisor}
HOST_ROOT=${FUSION_HOST_ROOT:-/host}
INSTALL_DIR="/opt/fusion-gvisor"
NSENTER_BIN=${FUSION_NSENTER_BIN:-nsenter}

host_exec() {
  "$NSENTER_BIN" -t 1 -m -u -i -n -p -- "$@"
}

has_runsc_config() {
  grep -Fq 'io.containerd.runsc.v1' "$1" && grep -Eq 'runtimes\.runsc([^a-zA-Z0-9_]|$)' "$1"
}

check_unmanaged_link() {
  path_rel=$1
  expected_target=$2
  full_path="${HOST_ROOT}${path_rel}"
  if [ -L "$full_path" ]; then
    actual=$(readlink "$full_path" || true)
    if [ "$actual" != "$expected_target" ]; then
      echo "refusing to replace unmanaged symlink ${path_rel} -> ${actual}" >&2
      exit 1
    fi
  elif [ -e "$full_path" ]; then
    echo "refusing to replace unmanaged binary ${path_rel}" >&2
    exit 1
  fi
}

render_runsc_snippet() {
  dump_file=$1
  if grep -Fq 'io.containerd.cri.v1.runtime' "$dump_file"; then
    cat <<'EOF'
[plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"
[plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runsc.options]
  TypeUrl = "io.containerd.runsc.v1.options"
EOF
  else
    cat <<'EOF'
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"
EOF
  fi
}

install_binaries() {
  check_unmanaged_link /usr/local/bin/runsc "${INSTALL_DIR}/runsc"
  check_unmanaged_link /usr/local/bin/containerd-shim-runsc-v1 "${INSTALL_DIR}/containerd-shim-runsc-v1"
  check_unmanaged_link /usr/bin/runsc "${INSTALL_DIR}/runsc"
  check_unmanaged_link /usr/bin/containerd-shim-runsc-v1 "${INSTALL_DIR}/containerd-shim-runsc-v1"

  changed=0
  if [ ! -x "${HOST_ROOT}${INSTALL_DIR}/runsc" ] ||
    [ ! -x "${HOST_ROOT}${INSTALL_DIR}/containerd-shim-runsc-v1" ] ||
    [ ! -d "${HOST_ROOT}${INSTALL_DIR}/gvisor-bin" ] ||
    ! host_exec "${INSTALL_DIR}/runsc" --version 2>/dev/null | grep -Fq "release-${EXPECTED_VERSION}"; then
    [ -x "${PAYLOAD_DIR}/runsc" ] && [ -x "${PAYLOAD_DIR}/containerd-shim-runsc-v1" ] && [ -d "${PAYLOAD_DIR}/gvisor-bin" ] || {
      echo "invalid gVisor payload directory: ${PAYLOAD_DIR}" >&2
      exit 1
    }
    stage="${HOST_ROOT}${INSTALL_DIR}.tmp.$$"
    backup="${HOST_ROOT}${INSTALL_DIR}.prev.$$"
    rm -rf "$stage" "$backup"
    mkdir -p "$stage"
    cp -a "${PAYLOAD_DIR}/." "$stage/"
    chmod -R a+rX "$stage"
    chmod 0755 "${stage}/runsc" "${stage}/containerd-shim-runsc-v1"
    if [ -e "${HOST_ROOT}${INSTALL_DIR}" ]; then
      mv "${HOST_ROOT}${INSTALL_DIR}" "$backup"
    fi
    mv "$stage" "${HOST_ROOT}${INSTALL_DIR}"
    rm -rf "$backup"
    changed=1
  fi

  mkdir -p "${HOST_ROOT}/usr/local/bin" "${HOST_ROOT}/usr/bin"
  ln -sfn "${INSTALL_DIR}/runsc" "${HOST_ROOT}/usr/local/bin/runsc"
  ln -sfn "${INSTALL_DIR}/containerd-shim-runsc-v1" "${HOST_ROOT}/usr/local/bin/containerd-shim-runsc-v1"
  ln -sfn "${INSTALL_DIR}/runsc" "${HOST_ROOT}/usr/bin/runsc"
  ln -sfn "${INSTALL_DIR}/containerd-shim-runsc-v1" "${HOST_ROOT}/usr/bin/containerd-shim-runsc-v1"

  host_exec /usr/local/bin/runsc --version | grep -Fq "release-${EXPECTED_VERSION}" || {
    echo "installed runsc version verification failed" >&2
    exit 1
  }
  INSTALL_CHANGED=$changed
}

configure_containerd() {
  tmp_work=$(mktemp -d)
  trap 'rm -rf "$tmp_work"' EXIT INT TERM HUP
  dump_file="$tmp_work/dump.toml"
  host_exec containerd --config /etc/containerd/config.toml config dump > "$dump_file"

  if has_runsc_config "$dump_file"; then
    CONFIG_CHANGED=0
    rm -rf "$tmp_work"
    trap - EXIT INT TERM HUP
    return 0
  fi

  dropin_dir="${HOST_ROOT}/etc/containerd/conf.d"
  dropin_file="${dropin_dir}/99-fusion-gvisor.toml"
  dropin_created_dir=0
  [ -d "$dropin_dir" ] || { mkdir -p "$dropin_dir"; dropin_created_dir=1; }
  render_runsc_snippet "$dump_file" > "$dropin_file"
  chmod 0644 "$dropin_file"

  if host_exec containerd --config /etc/containerd/config.toml config dump > "$tmp_work/dropin.toml" 2>/dev/null &&
    has_runsc_config "$tmp_work/dropin.toml"; then
    CONFIG_CHANGED=1
    rm -rf "$tmp_work"
    trap - EXIT INT TERM HUP
    return 0
  fi

  rm -f "$dropin_file"
  [ "$dropin_created_dir" = 1 ] && rmdir "$dropin_dir" 2>/dev/null || true

  cfg_file="${HOST_ROOT}/etc/containerd/config.toml"
  tmp_cfg="${HOST_ROOT}/etc/containerd/config.toml.fusion-tmp.$$"
  if [ -f "$cfg_file" ]; then
    cp "$cfg_file" "$tmp_cfg"
  else
    host_exec containerd config default > "$tmp_cfg"
  fi
  printf '\n' >> "$tmp_cfg"
  render_runsc_snippet "$dump_file" >> "$tmp_cfg"

  if ! host_exec containerd --config "/etc/containerd/$(basename "$tmp_cfg")" config dump > "$tmp_work/candidate.toml" 2>/dev/null ||
    ! has_runsc_config "$tmp_work/candidate.toml"; then
    rm -f "$tmp_cfg"
    echo "containerd candidate config validation failed" >&2
    exit 1
  fi
  mv "$tmp_cfg" "$cfg_file"
  chmod 0644 "$cfg_file"
  CONFIG_CHANGED=1
  rm -rf "$tmp_work"
  trap - EXIT INT TERM HUP
}

configure_sysctl() {
  sysctl_changed=0
  cur_userns=$(host_exec sysctl -n user.max_user_namespaces 2>/dev/null || echo 0)
  case "$cur_userns" in
    ''|*[!0-9]*) cur_userns=0 ;;
  esac
  if [ "$cur_userns" -lt 15000 ]; then
    mkdir -p "${HOST_ROOT}/etc/sysctl.d"
    sysctl_file="${HOST_ROOT}/etc/sysctl.d/999-fusion-gvisor.conf"
    cat > "$sysctl_file" <<'EOF'
# Required by gVisor (runsc gofer process) on Alibaba Cloud Linux where default is 0.
user.max_user_namespaces = 65536
EOF
    chmod 0644 "$sysctl_file"
    host_exec sysctl -p /etc/sysctl.d/999-fusion-gvisor.conf >/dev/null
    new_userns=$(host_exec sysctl -n user.max_user_namespaces 2>/dev/null || echo 0)
    case "$new_userns" in
      ''|*[!0-9]*) new_userns=0 ;;
    esac
    if [ "$new_userns" -lt 15000 ]; then
      echo "failed to raise user.max_user_namespaces (got=${new_userns})" >&2
      exit 1
    fi
    sysctl_changed=1
  fi
  SYSCTL_CHANGED=$sysctl_changed
}

restart_if_needed() {
  need_restart=0
  if [ "$INSTALL_CHANGED" = 1 ] || [ "$CONFIG_CHANGED" = 1 ]; then
    need_restart=1
  elif host_exec sh -ec 'command -v crictl >/dev/null 2>&1' 2>/dev/null; then
    if ! host_exec crictl --runtime-endpoint unix:///run/containerd/containerd.sock info 2>/dev/null | grep -Fq 'runsc'; then
      need_restart=1
    fi
  elif [ ! -f "${HOST_ROOT}/run/fusion-gvisor.ready" ]; then
    need_restart=1
  fi

  if [ "$need_restart" = 1 ]; then
    host_exec systemctl restart containerd
    attempts=0
    until host_exec systemctl is-active --quiet containerd; do
      attempts=$((attempts + 1))
      if [ "$attempts" -ge 30 ]; then
        echo "containerd did not become active in time" >&2
        exit 1
      fi
      sleep 1
    done
    if host_exec sh -ec 'command -v crictl >/dev/null 2>&1' 2>/dev/null; then
      attempts=0
      until host_exec crictl --runtime-endpoint unix:///run/containerd/containerd.sock info 2>/dev/null | grep -Fq 'runsc'; do
        attempts=$((attempts + 1))
        if [ "$attempts" -ge 15 ]; then
          echo "containerd CRI info did not report runsc runtime after restart" >&2
          exit 1
        fi
        sleep 1
      done
    fi
  fi

  mkdir -p "${HOST_ROOT}/run"
  printf 'gvisor=%s\n' "$EXPECTED_VERSION" > "${HOST_ROOT}/run/fusion-gvisor.ready"
  echo "Node gVisor ${EXPECTED_VERSION} ready (binaries_changed=${INSTALL_CHANGED}, config_changed=${CONFIG_CHANGED}, sysctl_changed=${SYSCTL_CHANGED}, restarted=${need_restart})."
}

run_pause() {
  trap 'exit 0' TERM INT HUP
  while :; do
    sleep 3600 &
    wait $! || exit 0
  done
}

case "${1:-}" in
  install)
    install_binaries
    configure_containerd
    configure_sysctl
    restart_if_needed
    ;;
  pause)
    run_pause
    ;;
  *)
    echo "usage: $0 <install|pause>" >&2
    exit 2
    ;;
esac
