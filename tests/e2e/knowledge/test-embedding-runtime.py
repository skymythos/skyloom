#!/usr/bin/env python3
"""Validate the independent AI Gateway BGE-M3 OpenAI embeddings backend."""
from __future__ import annotations

import argparse
import json
import math
import urllib.request


def request_json(url: str, api_key: str, payload: object | None = None) -> object:
    body = None if payload is None else json.dumps(payload).encode("utf-8")
    request = urllib.request.Request(url, data=body, headers={"Accept": "application/json", "Authorization": f"Bearer {api_key}"})
    if body is not None:
        request.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(request, timeout=180) as response:
        return json.load(response)


def vectors(payload: object, expected_count: int, expected_dimension: int) -> list[list[float]]:
    if not isinstance(payload, dict) or not isinstance(payload.get("data"), list):
        raise ValueError("response does not contain an OpenAI data array")
    ordered = sorted(payload["data"], key=lambda item: item.get("index", -1))
    if len(ordered) != expected_count:
        raise ValueError(f"expected {expected_count} vectors, got {len(ordered)}")
    result: list[list[float]] = []
    for item in ordered:
        vector = item.get("embedding")
        if not isinstance(vector, list) or len(vector) != expected_dimension:
            raise ValueError(f"expected dimension {expected_dimension}, got {len(vector) if isinstance(vector, list) else 'invalid'}")
        if not all(isinstance(value, (int, float)) and math.isfinite(value) for value in vector):
            raise ValueError("embedding contains a non-finite or non-numeric value")
        result.append([float(value) for value in vector])
    return result


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", required=True, help="OpenAI-compatible /v1 root")
    parser.add_argument("--api-key", required=True)
    parser.add_argument("--model", default="BAAI/bge-m3")
    parser.add_argument("--dimension", default=1024, type=int)
    parser.add_argument("--max-input-tokens", default=8192, type=int,
                        help="Configured embedding.maxInputTokens; bilingual fixtures require at least 64 tokens")
    args = parser.parse_args()
    if args.max_input_tokens < 64:
        parser.error("--max-input-tokens must be at least 64 for the bilingual fixtures")
    base_url = args.base_url.rstrip("/")
    catalog = request_json(f"{base_url}/models", args.api_key)
    ids = {item.get("id") for item in catalog.get("data", []) if isinstance(item, dict)} if isinstance(catalog, dict) else set()
    if args.model not in ids:
        raise ValueError(f"model {args.model!r} is absent from /v1/models: {sorted(ids)}")
    payload = request_json(f"{base_url}/embeddings", args.api_key, {"model": args.model, "input": ["企业知识库向量化验收", "embedding backend contract"]})
    vectors(payload, 2, args.dimension)
    # Keep the BGE-M3 fixture below the configured window, including special
    # tokens; the 2048-token installation still exercises more than 512 tokens.
    repetitions = min(700, max(1, (args.max_input_tokens - 2) // 8))
    long_document = "知识库检索上下文 " * repetitions
    long_payload = request_json(f"{base_url}/embeddings", args.api_key, {"model": args.model, "input": [long_document, "批量边界验证"]})
    vectors(long_payload, 2, args.dimension)
    print(json.dumps({"model": args.model, "dimension": args.dimension, "batch": 2, "longInputCharacters": len(long_document), "contextLimit": args.max_input_tokens}, ensure_ascii=False))


if __name__ == "__main__":
    main()
