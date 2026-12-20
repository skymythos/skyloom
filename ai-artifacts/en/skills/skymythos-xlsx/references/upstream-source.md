# Upstream source

- Repository: https://github.com/anthropics/skills
- Commit: `c82f95bc9d46711013adb11f692bcd915f559ce0`
- Path: `skills/xlsx`
- License: Apache-2.0 (see `LICENSE.txt`)

This Fusion distribution adapts upstream naming (`skymythos-xlsx`) and package metadata while keeping the original Apache-2.0 license and upstream scripts. `scripts/recalc.py` also adds a headless `OOXMLRecalcMode=0` `--convert-to xlsx` fallback for Debian `libreoffice-nogui` environments where Basic macro termination aborts without a display toolkit. Required CLI and Python/Node dependencies are preinstalled in the Fusion runtime image (`deploy/images/Dockerfile.toolchain`).
