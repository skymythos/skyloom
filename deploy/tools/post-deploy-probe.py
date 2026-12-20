#!/usr/bin/env python3
"""Post-deploy synthetic verification probe for Fusion minikube-ubuntu releases."""

from __future__ import annotations

import argparse
import json
import ssl
import subprocess
import sys
import urllib.error
import urllib.request
from typing import Any


def fetch_https(url: str, cacert_path: str, timeout: float = 10.0) -> tuple[int, str]:
    """Fetch HTTPS URL using an explicit CA file without skipping TLS verification."""
    ctx = ssl.create_default_context(cafile=cacert_path)
    req = urllib.request.Request(url, headers={"User-Agent": "fusion-post-deploy-probe/1"})
    try:
        with urllib.request.urlopen(req, context=ctx, timeout=timeout) as resp:
            return int(resp.status), resp.read(4096).decode("utf-8", errors="replace")
    except urllib.error.HTTPError as err:
        return int(err.code), err.read(1024).decode("utf-8", errors="replace")


def run_kubectl_json(context: str, namespace: str, args: list[str]) -> dict[str, Any]:
    cmd = ["kubectl", "--context", context, "-n", namespace, *args, "-o", "json"]
    raw = subprocess.check_output(cmd, text=True)
    return json.loads(raw)


def verify_deployments(
    deployments_payload: dict[str, Any],
    expected_images: dict[str, str],
) -> tuple[list[str], dict[str, Any]]:
    errors: list[str] = []
    summary: dict[str, Any] = {}
    by_name = {
        item["metadata"]["name"]: item for item in deployments_payload.get("items", [])
    }

    for name, expected_img in expected_images.items():
        if not expected_img:
            continue
        dep = by_name.get(name)
        if dep is None:
            errors.append(f"missing deployment {name}")
            continue
        spec_replicas = int(dep.get("spec", {}).get("replicas", 1))
        ready_replicas = int(dep.get("status", {}).get("readyReplicas", 0))
        images = [
            c.get("image", "")
            for c in dep.get("spec", {}).get("template", {}).get("spec", {}).get("containers", [])
        ]
        summary[name] = {
            "readyReplicas": ready_replicas,
            "specReplicas": spec_replicas,
            "images": images,
        }
        if ready_replicas < spec_replicas:
            errors.append(
                f"deployment {name} not ready ({ready_replicas}/{spec_replicas})"
            )
        if expected_img not in images:
            errors.append(
                f"deployment {name} images {images} missing expected {expected_img}"
            )
    return errors, summary


def verify_gateway_routes(
    gateway_payload: dict[str, Any],
    route_payload: dict[str, Any],
) -> list[str]:
    errors: list[str] = []
    gateways = gateway_payload.get("items", [])
    if not gateways:
        return ["no Gateway resources found"]
    for gw in gateways:
        name = gw.get("metadata", {}).get("name", "<unknown>")
        conditions = {c["type"]: c["status"] for c in gw.get("status", {}).get("conditions", [])}
        if conditions.get("Programmed") != "True":
            errors.append(f"gateway {name} Programmed={conditions.get('Programmed')}")
    routes = route_payload.get("items", [])
    if not routes:
        errors.append("no HTTPRoute resources found")
    for route in routes:
        name = route.get("metadata", {}).get("name", "<unknown>")
        parents = route.get("status", {}).get("parents", [])
        accepted = any(
            any(c.get("type") == "Accepted" and c.get("status") == "True" for c in p.get("conditions", []))
            for p in parents
        )
        if not accepted:
            errors.append(f"httproute {name} has no Accepted=True parent condition")
    return errors


def evaluate_endpoints(
    public_url: str,
    cacert_path: str,
    fetcher=fetch_https,
) -> tuple[list[str], dict[str, Any]]:
    base = public_url.rstrip("/")
    checks: dict[str, Any] = {}
    errors: list[str] = []

    for path in ("/healthz", "/readyz", "/"):
        code, body = fetcher(f"{base}{path}", cacert_path)
        checks[path] = {"status": code}
        if code != 200:
            errors.append(f"GET {base}{path} returned HTTP {code}")
        elif path == "/healthz":
            try:
                parsed = json.loads(body)
                if parsed.get("data", {}).get("status") != "ok":
                    errors.append(f"/healthz unexpected payload: {body}")
            except ValueError as err:
                errors.append(f"/healthz invalid JSON: {err}")
        elif path == "/readyz":
            try:
                parsed = json.loads(body)
                if parsed.get("status") != "ready":
                    errors.append(f"/readyz unexpected payload: {body}")
            except ValueError as err:
                errors.append(f"/readyz invalid JSON: {err}")
    return errors, checks


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--context", default="minikube-ubuntu")
    parser.add_argument("--namespace", default="fusion")
    parser.add_argument("--public-url", default="https://harness.dev.skymythos.ai")
    parser.add_argument("--cacert", required=True)
    parser.add_argument("--control-plane-image", default="")
    parser.add_argument("--mcp-gateway-image", default="")
    args = parser.parse_args(argv)

    all_errors: list[str] = []
    deployments = run_kubectl_json(args.context, args.namespace, ["get", "deployments"])
    gateways = run_kubectl_json(args.context, args.namespace, ["get", "gateways.gateway.networking.k8s.io"])
    routes = run_kubectl_json(args.context, args.namespace, ["get", "httproutes.gateway.networking.k8s.io"])

    dep_errors, dep_summary = verify_deployments(
        deployments,
        {
            "fusion-control-plane": args.control_plane_image,
            "fusion-sandbox-gateway": args.control_plane_image,
            "fusion-mcp-gateway": args.mcp_gateway_image,
            "fusion-lark-mcp": args.mcp_gateway_image,
        },
    )
    gw_errors = verify_gateway_routes(gateways, routes)
    ep_errors, ep_summary = evaluate_endpoints(args.public_url, args.cacert)
    all_errors.extend(dep_errors)
    all_errors.extend(gw_errors)
    all_errors.extend(ep_errors)

    report = {
        "ok": not all_errors,
        "deployments": dep_summary,
        "endpoints": ep_summary,
        "errors": all_errors,
    }
    print(json.dumps(report, indent=2))
    return 0 if not all_errors else 1


if __name__ == "__main__":
    raise SystemExit(main())
