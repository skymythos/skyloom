#!/bin/sh
set -eu

model_dir=${MODEL_DIRECTORY:-/models}
model_path="${model_dir}/${MODEL_FILE}"
partial_path="${model_path}.part"

mkdir -p "$model_dir"

if [ -f "$model_path" ]; then
  actual_sha=$(sha256sum "$model_path" | awk '{print $1}')
  if [ "$actual_sha" = "$MODEL_SHA256" ]; then
    exit 0
  fi
  rm -f "$model_path"
fi

download() {
  curl --fail --location --retry 5 --retry-all-errors \
    --connect-timeout 15 --max-time 1800 \
    "$@" --output "$partial_path" "$MODEL_URL"
}

if [ -f "$partial_path" ]; then
  # A server may reject Range requests. Discard that partial cache and retry a
  # complete transfer instead of leaving the Pod permanently unable to seed.
  if ! download --continue-at -; then
    rm -f "$partial_path"
    download
  fi
else
  download
fi

actual_sha=$(sha256sum "$partial_path" | awk '{print $1}')
if [ "$actual_sha" != "$MODEL_SHA256" ]; then
  rm -f "$partial_path"
  echo "downloaded embedding model SHA-256 does not match" >&2
  exit 1
fi
mv "$partial_path" "$model_path"
