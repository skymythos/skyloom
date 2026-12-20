#!/usr/bin/env python3
"""校验 CaseSpec、RunMatrix 及发布集数量；不执行 Planner 或 Runner。"""

import argparse
import json
import pathlib
import sys

from jsonschema import Draft202012Validator


ROOT = pathlib.Path(__file__).resolve().parent


def read_json(path):
    with path.open(encoding="utf-8") as stream:
        return json.load(stream)


def validate_schema(document, schema, path):
    errors = sorted(Draft202012Validator(schema).iter_errors(document), key=lambda item: list(map(str, item.path)))
    if errors:
        details = "; ".join(f"{'.'.join(map(str, error.path)) or '<root>'}: {error.message}" for error in errors)
        raise ValueError(f"{path}: {details}")


def validate_cases(case_dir, release):
    schema = read_json(ROOT / "case.schema.json")
    paths = sorted(path for path in case_dir.glob("*.json") if path.name != "run-matrix.json")
    if not paths:
        raise ValueError(f"{case_dir}: no cases")
    cases = {}
    for path in paths:
        case = read_json(path)
        validate_schema(case, schema, path)
        case_id = case["id"]
        if path.stem != case_id:
            raise ValueError(f"{path}: filename must match id")
        if case_id in cases:
            raise ValueError(f"duplicate case id {case_id}")
        positive = case_id.startswith("P")
        if positive != (case["kind"] == "positive"):
            raise ValueError(f"{case_id}: kind disagrees with id")
        variant = int(case_id[-2:])
        if positive and case["split"] != ("development" if variant <= 3 else "holdout"):
            raise ValueError(f"{case_id}: positive split disagrees with frozen V01-V03/V04-V05 boundary")
        if case["runnerAcceptance"]["method"] == "execute" and not case["runnerAcceptance"]["artifactRef"]:
            raise ValueError(f"{case_id}: execution requires artifactRef")
        if case["runnerAcceptance"]["method"] == "not_applicable" and not case["runnerAcceptance"]["notApplicableReason"]:
            raise ValueError(f"{case_id}: not_applicable requires reason")
        if release and case["provenance"]["status"] != "reviewed":
            raise ValueError(f"{case_id}: example cannot enter release dataset")
        for gate in ("G1", "G5", "G6"):
            if case["gates"][gate]["method"] != "blind_annotation":
                raise ValueError(f"{case_id}: {gate} requires independent blind annotation")
        cases[case_id] = case
    if release:
        expected = {f"P{scenario:02d}-V{variant:02d}" for scenario in range(1, 25) for variant in range(1, 6)}
        expected |= {f"N{category:02d}-V{variant:02d}" for category in range(1, 9) for variant in range(1, 6)}
        if cases.keys() != expected:
            missing, extra = sorted(expected - cases.keys()), sorted(cases.keys() - expected)
            raise ValueError(f"release case count/IDs invalid: missing={missing}, extra={extra}")
    return cases


def validate_matrix(path, release):
    matrix = read_json(path)
    validate_schema(matrix, read_json(ROOT / "run-matrix.schema.json"), path)
    seen = set()
    for combination in matrix["combinations"]:
        key = tuple(combination[field] for field in ("planningModelRevision", "protocol", "executionCapabilityProfile"))
        if key in seen:
            raise ValueError(f"duplicate RunMatrix combination {key}")
        seen.add(key)
        if release and combination["status"] != "declared":
            raise ValueError(f"example combination cannot enter release RunMatrix: {key}")
    return matrix


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--case-dir", type=pathlib.Path, default=ROOT / "examples")
    parser.add_argument("--matrix", type=pathlib.Path, default=ROOT / "examples" / "run-matrix.json")
    parser.add_argument("--release", action="store_true", help="require all 120 positive and 40 negative reviewed cases")
    args = parser.parse_args()
    try:
        cases = validate_cases(args.case_dir, args.release)
        matrix = validate_matrix(args.matrix, args.release)
    except (ValueError, OSError, json.JSONDecodeError) as error:
        print(f"INVALID: {error}", file=sys.stderr)
        return 1
    positives = sum(case["kind"] == "positive" for case in cases.values())
    print(f"VALID ({'release' if args.release else 'development'} schema): {positives} positive, {len(cases) - positives} negative CaseSpecs, {len(matrix['combinations'])} combinations")
    return 0


if __name__ == "__main__":
    sys.exit(main())
