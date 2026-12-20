#!/usr/bin/env python3
"""重跑 Run 验收。用法：run.py all | J1 | ... | J12。失败时退出码为 1。"""

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402
import execute  # noqa: E402
import journeys  # noqa: E402


def run_named(name):
    print(f"== {name}", flush=True)
    try:
        journeys.JOURNEYS[name]()
    except execute.Unverified as error:
        print(error)
        print(f"{name} 退出码 1")
        return 1
    except (execute.JourneyFailure, lib.APIError) as error:
        print(error, file=sys.stderr)
        print(f"{name} 退出码 1", file=sys.stderr)
        return 1
    print(f"{name} 退出码 0")
    return 0


def main(argv):
    names = list(journeys.JOURNEYS) if not argv or argv == ["all"] else argv
    unknown = [name for name in names if name not in journeys.JOURNEYS]
    if unknown:
        print("未知旅程：" + "、".join(unknown), file=sys.stderr)
        return 2
    code = 0
    for name in names:
        code = run_named(name) or code
    print(f"退出码 {code}")
    return code


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
