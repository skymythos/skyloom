import assert from "node:assert/strict";
import test from "node:test";
import {
  classifyProviderFailure,
  sessionFailureMeta,
  supportsSessionFailure,
} from "../src/failure.js";

test("supportsSessionFailure checks JetBrains air v1 sessionFailure capability", () => {
  assert.equal(supportsSessionFailure(undefined), false);
  assert.equal(supportsSessionFailure({}), false);
  assert.equal(
    supportsSessionFailure({
      _meta: { jetbrains: { air: { version: 1, capabilities: ["other"] } } },
    }),
    false,
  );
  assert.equal(
    supportsSessionFailure({
      _meta: {
        jetbrains: { air: { version: 2, capabilities: ["sessionFailure"] } },
      },
    }),
    false,
  );
  assert.equal(
    supportsSessionFailure({
      _meta: {
        jetbrains: { air: { version: 1, capabilities: ["sessionFailure"] } },
      },
    }),
    true,
  );
});

test("classifyProviderFailure classifies HTTP statuses, transport failures, and redacts secrets", () => {
  const gateway502 = classifyProviderFailure(
    '502 {"type":"error","error":{"type":"transport_error","message":"upstream failed with Bearer top-secret-token and sk-secret123456"}}',
    ["top-secret-token"],
  );
  assert.deepEqual(gateway502, {
    category: "upstream_unavailable",
    safeMessage: "Model gateway returned HTTP 502 (transport_error)",
    retryable: true,
    statusCode: 502,
  });
  assert.equal(gateway502.safeMessage.includes("top-secret-token"), false);
  assert.equal(gateway502.safeMessage.includes("sk-secret123456"), false);

  const rejected400 = classifyProviderFailure(
    'OpenAI API error (400): {"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"Unsupported parameter: max_tokens with secret-key"}}',
    ["secret-key"],
  );
  assert.deepEqual(rejected400, {
    category: "provider_rejected",
    safeMessage: "Model gateway rejected the request (HTTP 400: unsupported_parameter)",
    retryable: false,
    statusCode: 400,
  });

  assert.deepEqual(classifyProviderFailure("401 Unauthorized"), {
    category: "authentication_failed",
    safeMessage: "Model gateway rejected credentials (HTTP 401)",
    retryable: false,
    statusCode: 401,
  });

  assert.deepEqual(classifyProviderFailure("HTTP 403 Forbidden"), {
    category: "access_denied",
    safeMessage: "Model gateway denied access (HTTP 403)",
    retryable: false,
    statusCode: 403,
  });

  assert.deepEqual(classifyProviderFailure("429 rate_limit_error"), {
    category: "rate_limited",
    safeMessage: "Model gateway rate limited the request (HTTP 429)",
    retryable: true,
    statusCode: 429,
  });

  assert.deepEqual(classifyProviderFailure("UND_ERR_HEADERS_TIMEOUT"), {
    category: "timeout",
    safeMessage: "Model gateway request timed out",
    retryable: true,
  });

  assert.deepEqual(classifyProviderFailure("fetch failed: ECONNREFUSED"), {
    category: "upstream_unavailable",
    safeMessage: "Model gateway connection failed",
    retryable: true,
  });

  const htmlFallback = classifyProviderFailure(
    "<html><body>upstream proxy secret-abc leaked</body></html>",
    ["secret-abc"],
  );
  assert.deepEqual(htmlFallback, {
    category: "provider_error",
    safeMessage: "Model provider returned an error",
    retryable: false,
  });
});

test("sessionFailureMeta formats active JetBrains air sessionFailure payload", () => {
  const meta = sessionFailureMeta("turn-42", {
    category: "upstream_unavailable",
    safeMessage: "Model gateway returned HTTP 502 (transport_error)",
    retryable: true,
    statusCode: 502,
  });
  assert.deepEqual(meta, {
    jetbrains: {
      air: {
        version: 1,
        sessionFailure: {
          id: "turn-42",
          revision: 1,
          phase: "active",
          category: "upstream_unavailable",
          source: "pi",
          safeMessage: "Model gateway returned HTTP 502 (transport_error)",
          retryable: true,
          statusCode: 502,
        },
      },
    },
  });
});
