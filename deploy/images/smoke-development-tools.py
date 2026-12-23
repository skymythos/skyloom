#!/usr/bin/env python3
"""在无网络开发机容器中验证真实用户安装和命令可发现性。"""
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import zipfile


def run(arguments, cwd, environment=None):
    result = subprocess.run(arguments, cwd=cwd, env=environment, text=True,
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                            timeout=90, check=False)
    if result.returncode:
        raise RuntimeError(f"{arguments!r} failed ({result.returncode}):\n{result.stdout}")
    return result.stdout.strip()


def node_package(root, name):
    target = root / f"{name}.tgz"
    files = {
        "package/package.json": json.dumps({"name": name, "version": "1.0.0", "bin": {name: "cli.js"}}),
        "package/cli.js": f'#!/usr/bin/env node\nconsole.log("{name}-ok");\n',
    }
    with tarfile.open(target, "w:gz") as archive:
        for path, content in files.items():
            data = content.encode()
            info = tarfile.TarInfo(path)
            info.size, info.mode = len(data), 0o755 if path.endswith(".js") else 0o644
            archive.addfile(info, io.BytesIO(data))
    return target


def python_wheel(root):
    target = root / "fusion_smoke_python-1.0.0-py3-none-any.whl"
    metadata = "fusion_smoke_python-1.0.0.dist-info/"
    with zipfile.ZipFile(target, "w") as archive:
        archive.writestr("fusion_smoke_python.py", 'def main():\n    print("fusion-smoke-python-ok")\n')
        archive.writestr(metadata + "METADATA", "Metadata-Version: 2.1\nName: fusion-smoke-python\nVersion: 1.0.0\n")
        archive.writestr(metadata + "WHEEL", "Wheel-Version: 1.0\nGenerator: fusion-smoke\nRoot-Is-Purelib: true\nTag: py3-none-any\n")
        archive.writestr(metadata + "entry_points.txt", "[console_scripts]\nfusion-smoke-python = fusion_smoke_python:main\n")
        archive.writestr(metadata + "RECORD", "")
    return target


def main():
    with tempfile.TemporaryDirectory(prefix="fusion-user-tools-") as directory:
        root = Path(directory)
        run(["npm", "install", "--global", "--offline", "--ignore-scripts", "--no-audit", "--no-fund", str(node_package(root, "fusion-smoke-npm"))], root)
        run(["pnpm", "add", "--global", "--offline", "--ignore-scripts", str(node_package(root, "fusion-smoke-pnpm"))], root)
        run(["python3", "-m", "pip", "install", "--no-index", "--disable-pip-version-check", str(python_wheel(root))], root)
        go = root / "go"
        go.mkdir()
        (go / "go.mod").write_text("module example.invalid/fusion-smoke-go\n\ngo 1.23.0\n")
        (go / "main.go").write_text('package main\nimport "fmt"\nfunc main(){fmt.Println("fusion-smoke-go-ok")}\n')
        run(["go", "install", "."], go)
        rust = root / "rust"
        (rust / "src").mkdir(parents=True)
        (rust / "Cargo.toml").write_text('[package]\nname="fusion-smoke-rust"\nversion="0.1.0"\nedition="2021"\n')
        (rust / "src/main.rs").write_text('fn main() { println!("fusion-smoke-rust-ok"); }\n')
        run(["cargo", "install", "--offline", "--path", str(rust)], root)
        commands = ["fusion-smoke-npm", "fusion-smoke-pnpm", "fusion-smoke-python", "fusion-smoke-go", "fusion-smoke-rust"]
        for command in commands:
            output = run([command], root)
            if output != command + "-ok":
                raise RuntimeError(f"unexpected {command} output: {output!r}")
            print(f"{command}: install + PATH + execution passed", flush=True)
        # HOME 变化不能让 Python 的 user site 或 npm 用户配置漂移到会话临时目录。
        agent_home = root / "agent-home"
        agent_home.mkdir()
        environment = dict(os.environ, HOME=str(agent_home))
        for command in commands:
            if run([command], root, environment) != command + "-ok":
                raise RuntimeError(f"{command} failed with isolated Agent HOME")
        if run(["npm", "config", "get", "prefix"], root, environment) != run(["npm", "config", "get", "prefix"], root):
            raise RuntimeError("npm prefix changed with Agent HOME")
        print("isolated Agent HOME: all user CLIs passed", flush=True)


if __name__ == "__main__":
    main()
