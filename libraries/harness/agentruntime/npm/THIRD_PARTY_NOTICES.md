# Bundled Agent Runtime Third-Party Notices

The default `fusion-runtime` image bundles only permissive open-source Agent Harnesses (`Pi`, `Codex`, and `DeepSeek Harness`). Optional Harnesses (`Claude Code` and `Qwen Code`) are excluded from the default image and may be installed separately by operators through `deploy/images/build-runtime-overlay.sh`.

## Bundled Harnesses

- **Codex CLI & Codex ACP** (`@openai/codex`, `@agentclientprotocol/codex-acp`) — Licensed under the Apache License, Version 2.0. Patched files in `@agentclientprotocol/codex-acp` carry modification notices in accordance with Section 4(b) of the Apache License 2.0.
- **Pi Coding Agent** (`@earendil-works/pi-*`) — Licensed under the MIT License.
- **DeepSeek Harness** (`@deepseek-ai/dsh*`) — Licensed under the MIT License. Note: `@deepseek-ai/libreoffice-kit*` (`MPL-2.0`) is stripped and excluded during build preparation.

## Dynamically Loaded Native Shared Libraries

- **`sharp` & `@img/sharp-libvips-*`** (pulled by `@deepseek-ai/dsh-attachment-local`)
  - `sharp` is licensed under the Apache License, Version 2.0 (`https://github.com/lovell/sharp`).
  - Prebuilt `libvips` shared libraries (`@img/sharp-libvips-*`) are dynamically linked and distributed under the **GNU Lesser General Public License v3.0 or later (`LGPL-3.0-or-later`)**.
  - Corresponding upstream build scripts and source code for `sharp-libvips` are available at `https://github.com/lovell/sharp-libvips` and `https://github.com/libvips/libvips`. Users may replace the shared library files under `/opt/fusion/harness/node_modules/@img/` in standard OCI container layers.
