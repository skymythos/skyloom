"""复用现有 OpenAPI 读取器与 Go lexer，提取直接注册和共享注册 helper 的证据。"""

import ast
import json
from pathlib import Path
import runpy


ROOT = Path(__file__).resolve().parents[2]
MATRIX_CHECK = runpy.run_path(str(ROOT / "scripts/check-http-api-migration-matrix.py"))


def literal(token):
    value = token[1]
    return value[1:-1].replace("\r", "") if value.startswith("`") else ast.literal_eval(value)


def routes(source):
    tokens = [(m.lastgroup, m.group()) for m in MATRIX_CHECK["GO_TOKENS"].finditer(source)
              if m.lastgroup not in {"comment", "space"}]
    found = set(MATRIX_CHECK["registered_routes"](source))
    for index, token in enumerate(tokens[:-2]):
        if token[1] not in {"handleAll", "handleEachWrapped"} or tokens[index + 1][1] != "(":
            continue
        depth = 1
        for kind, value in tokens[index + 2:]:
            depth += (value == "(") - (value == ")")
            if depth == 0:
                break
            if kind == "string":
                found.add(literal((kind, value)))
    return sorted(found)


def declarations(source):
    """识别 Handler.Paths 所用路由表；这是声明证据，不冒充 ServeMux 已挂载。"""
    tokens = [(m.lastgroup, m.group()) for m in MATRIX_CHECK["GO_TOKENS"].finditer(source)
              if m.lastgroup not in {"comment", "space"}]
    prefixes = {tokens[i][1]: literal(tokens[i + 2]) for i in range(len(tokens) - 2)
                if tokens[i][0] == "identifier" and "prefix" in tokens[i][1].lower()
                and tokens[i + 1][1] == "=" and tokens[i + 2][0] == "string"
                and literal(tokens[i + 2]).startswith("/api/")}
    found = set()
    for index, token in enumerate(tokens[:-1]):
        if token[0] != "string" or tokens[index + 1][1] != ":":
            continue
        value = literal(token)
        if index > 1 and tokens[index - 1][1] == "+":
            value = prefixes.get(tokens[index - 2][1], "") + value
        elif not value.startswith("/api/") and len(prefixes) == 1:
            value = next(iter(prefixes.values())) + value
        following = [t[1] for t in tokens[index + 2:index + 8]]
        for method in ("Get", "Post", "Put", "Patch", "Delete", "Head", "Options", "Trace"):
            if value.startswith("/api/") and f"Method{method}" in following:
                found.add(f"{method.upper()} {value}")
    return sorted(found)


def main():
    entries = []
    application = ROOT / "components/control-plane/internal/bootstrap/application"
    for path in sorted(application.rglob("*.go")):
        if not path.name.endswith("_test.go"):
            entries += [{"pattern": pattern, "file": str(path.relative_to(ROOT))}
                        for pattern in routes(path.read_text())]
    if not entries:
        raise ValueError("后端注册证据为空，拒绝空报告")
    declared = []
    for path in sorted((ROOT / "components/control-plane/internal/transport/httpapi").rglob("*.go")):
        if not path.name.endswith(("_test.go", ".gen.go")):
            declared += [{"pattern": pattern, "file": str(path.relative_to(ROOT))}
                         for pattern in declarations(path.read_text())]
    print(json.dumps({"registrations": entries, "declarations": declared}))


if __name__ == "__main__":
    main()
