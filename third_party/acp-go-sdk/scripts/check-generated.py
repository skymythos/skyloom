#!/usr/bin/env python3
"""离线核验 schema 来源校验和与生成结果，失败时不修改工作区。"""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile


def main():
    root = Path(__file__).resolve().parents[1]
    manifest = json.loads((root / "schema/sources.json").read_text())
    for source in manifest["sources"]:
        for path, expected in source["sha256"].items():
            actual = hashlib.sha256((root / path).read_bytes()).hexdigest()
            if actual != expected:
                raise SystemExit(f"schema checksum changed: {path}")
    with tempfile.TemporaryDirectory(prefix="fusion-acp-generate-") as directory:
        subprocess.run(
            ["go", "run", ".", "--schema", str(root / "schema"), "--out", directory],
            cwd=root / "cmd/generate",
            env={**os.environ, "GOWORK": "off"},
            check=True,
        )
        generated = list(Path(directory).glob("*_gen.go"))
        if not generated:
            raise SystemExit("generator produced no Go files")
        for path in generated:
            if path.read_bytes() != (root / path.name).read_bytes():
                raise SystemExit(f"generated file drift: {path.name}; run make generate")
    print("schema checksums and generated files match")


if __name__ == "__main__":
    main()
