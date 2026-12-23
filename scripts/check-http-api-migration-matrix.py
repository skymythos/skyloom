#!/usr/bin/env python3
"""Validate the frozen legacy inventory against the final HTTP/SSE contract."""

from __future__ import annotations

import ast
import csv
import re
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
MATRIX = ROOT / "api/openapi/http-api-migration-matrix.tsv"
BUNDLE = ROOT / "api/openapi/bundle/openapi.yaml"
OPERATION_MAP = ROOT / "components/console/web/src/api/operation-map.ts"
LEGACY_RPC = ROOT / "components/control-plane/internal/transport/rpc"
EXISTING_ROUTES = ROOT / "api/openapi/http-api-existing-route-matrix.tsv"
OVERRIDES = {
    "auth.me": ("GET", "/api/v1/auth/me"),
    "capability.resolve": ("POST", "/api/v1/capability/resolve"),
}
GO_TOKENS = re.compile(
    r'(?P<comment>//[^\n]*|/\*.*?\*/)|(?P<string>"(?:\\.|[^"\\])*"|`[^`]*`)|'
    r"(?P<rune>'(?:\\.|[^'\\])*')|(?P<identifier>[A-Za-z_][A-Za-z_0-9]*)|"
    r'(?P<space>\s+)|(?P<punctuation>.)',
    re.DOTALL,
)


def registered_routes(source: str) -> set[str]:
    """只读取实际调用的首个字符串参数，注释和字符串中的伪调用不参与匹配。"""
    tokens = [
        (match.lastgroup, match.group())
        for match in GO_TOKENS.finditer(source)
        if match.lastgroup not in {"comment", "space"}
    ]
    routes = set()
    for index in range(len(tokens) - 5):
        receiver, dot, method, opening, literal, comma = tokens[index:index + 6]
        if receiver != ("identifier", "mux") or dot[1] != ".":
            continue
        if method not in {("identifier", "Handle"), ("identifier", "HandleFunc")}:
            continue
        if opening[1] != "(" or literal[0] != "string" or comma[1] != ",":
            continue
        value = literal[1]
        routes.add(value[1:-1].replace("\r", "") if value.startswith("`") else ast.literal_eval(value))
    return routes


def check_existing_routes() -> None:
    application = ROOT / "components/control-plane/internal/bootstrap/application"
    mounted = set()
    for path in application.rglob("*.go"):
        if not path.name.endswith("_test.go"):
            mounted.update(registered_routes(path.read_text()))
    with EXISTING_ROUTES.open(newline="") as stream:
        existing = list(csv.DictReader(stream, delimiter="\t"))
    for row in existing:
        pattern = row["legacy_route"]
        _, route = pattern.split(" ", 1)
        if row["disposition"] == "exception":
            if pattern not in mounted:
                raise SystemExit(f"declared protocol exception is not mounted: {pattern}")
        elif pattern in mounted or route in mounted:
            raise SystemExit(f"retired business route remains mounted: {pattern}")
    if any(re.match(r"^(?:PATCH|DELETE) /api/v1/", pattern) for pattern in mounted):
        raise SystemExit("business PATCH/DELETE route remains mounted")


def bundled_operations() -> set[tuple[str, str]]:
    operations: set[tuple[str, str]] = set()
    current_path = ""
    for line in BUNDLE.read_text().splitlines():
        path_match = re.match(r"^  (/[^:]+):$", line)
        if path_match:
            current_path = path_match.group(1)
            continue
        method_match = re.match(r"^    (get|post):$", line)
        if current_path and method_match:
            operations.add((method_match.group(1).upper(), current_path))
    return operations


def operation_aliases() -> set[str]:
    return set(re.findall(r'^  "([^"]+)": \{$', OPERATION_MAP.read_text(), re.MULTILINE))


def main() -> None:
    with MATRIX.open(newline="") as stream:
        rows = list(csv.DictReader(stream, delimiter="\t"))
    methods = [row["legacy_method"] for row in rows]
    if len(methods) != len(set(methods)):
        raise SystemExit("duplicate legacy_method in frozen migration matrix")
    if LEGACY_RPC.exists():
        raise SystemExit("legacy RPC transport directory still exists")

    openapi = bundled_operations()
    missing_contracts = sorted(
        OVERRIDES.get(row["legacy_method"], (row["http_method"], row["path"]))
        for row in rows
        if OVERRIDES.get(row["legacy_method"], (row["http_method"], row["path"])) not in openapi
    )
    if missing_contracts:
        raise SystemExit(f"OpenAPI coverage mismatch: {missing_contracts}")

    http_aliases = {row["legacy_method"] for row in rows if row["transport"] == "http"}
    aliases = operation_aliases()
    if not http_aliases.issubset(aliases):
        raise SystemExit(f"frontend operation map missing aliases: {sorted(http_aliases - aliases)}")

    for path in [
        ROOT / "components/console/web/src/lib/http-api.ts",
        ROOT / "components/control-plane/internal/bootstrap/application/main.go",
    ]:
        source = path.read_text()
        for forbidden in ["/rpc/v1", "callRPC", "RPCClientError", '"jsonrpc"']:
            if forbidden in source:
                raise SystemExit(f"legacy transport token {forbidden!r} remains in {path.relative_to(ROOT)}")

    check_existing_routes()

    console_sources = "\n".join(
        path.read_text()
        for path in (ROOT / "components/console/web/src").rglob("*.ts*")
        if ".test." not in path.name and "/api/generated/" not in str(path)
    )
    if re.search(r'method:\s*["\'](?:PATCH|DELETE)["\']', console_sources):
        raise SystemExit("Console business PATCH/DELETE request remains")

    sse_count = sum(row["transport"] == "sse" for row in rows)
    print(f"valid: {len(rows)} frozen operations ({len(rows) - sse_count} HTTP, {sse_count} SSE)")


if __name__ == "__main__":
    main()
