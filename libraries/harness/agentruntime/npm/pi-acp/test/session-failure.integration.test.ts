import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:http";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { Readable, Writable } from "node:stream";
import test from "node:test";
import {
  ClientSideConnection,
  PROTOCOL_VERSION,
  ndJsonStream,
  type SessionNotification,
} from "@agentclientprotocol/sdk";

test(
  "real ACP stdio -> native Pi CLI propagates sanitized sessionFailure on gateway HTTP errors",
  { timeout: 30_000 },
  async () => {
    let responseStatus = 400;
    let responseBody = JSON.stringify({
      type: "error",
      error: {
        type: "invalid_request_error",
        code: "unsupported_parameter",
        message: "upstream rejected test-secret",
      },
    });
    const server = createServer((_req, res) => {
      res.writeHead(responseStatus, { "content-type": "application/json" });
      res.end(responseBody);
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const port = (server.address() as { port: number }).port;

    const work = await mkdtemp(join(tmpdir(), "fusion-pi-acp-fail-"));
    const agentDir = join(work, "agent");
    await mkdir(agentDir);
    await writeFile(
      join(agentDir, "models.json"),
      JSON.stringify({
        providers: {
          anthropic: {
            baseUrl: `http://127.0.0.1:${port}`,
            api: "anthropic-messages",
            apiKey: "$TEST_PI_KEY",
            authHeader: true,
            models: [
              {
                id: "anthropic-model",
                contextWindow: 8192,
                maxTokens: 321,
                input: ["text"],
                reasoning: false,
              },
            ],
          },
        },
      }),
    );
    await writeFile(
      join(agentDir, "settings.json"),
      JSON.stringify({
        defaultProvider: "anthropic",
        defaultModel: "anthropic-model",
        retry: { enabled: false },
      }),
    );

    const startAdapter = () =>
      spawn(process.execPath, ["--import", "tsx", resolve("src/cli.ts")], {
        cwd: resolve("."),
        env: {
          ...process.env,
          PI_CODING_AGENT_DIR: agentDir,
          FUSION_PI_EXECUTABLE: resolve("../node_modules/.bin/pi"),
          TEST_PI_KEY: "test-secret",
        },
        stdio: ["pipe", "pipe", "pipe"],
      });

    const child = startAdapter();
    const legacyChild = startAdapter();
    try {
      const connection = new ClientSideConnection(
        () =>
          ({
            sessionUpdate() {},
            requestPermission() {
              return { outcome: { outcome: "cancelled" } };
            },
          }) as never,
        ndJsonStream(
          Writable.toWeb(child.stdin) as WritableStream<Uint8Array>,
          Readable.toWeb(child.stdout) as ReadableStream<Uint8Array>,
        ),
      );
      await connection.initialize({
        protocolVersion: PROTOCOL_VERSION,
        clientCapabilities: {
          _meta: {
            jetbrains: {
              air: { version: 1, capabilities: ["sessionFailure"] },
            },
          },
        } as never,
      });
      await connection.authenticate({
        methodId: "gateway",
        _meta: {
          gateway: {
            baseUrl: `http://127.0.0.1:${port}`,
            providerName: "anthropic",
            headers: { Authorization: "Bearer test-secret" },
          },
        },
      });
      const session = await connection.newSession({ cwd: work, mcpServers: [] });

      const rejected400 = await connection.prompt({
        sessionId: session.sessionId,
        prompt: [{ type: "text", text: "hello" }],
        _meta: { "fusion.io/turnId": "turn-400" },
      });
      assert.equal(rejected400.stopReason, "end_turn");
      const air400 = (
        rejected400._meta as {
          jetbrains?: { air?: { sessionFailure?: Record<string, unknown> } };
        }
      )?.jetbrains?.air?.sessionFailure;
      assert.ok(air400);
      assert.equal(air400.phase, "active");
      assert.equal(air400.category, "provider_rejected");
      assert.equal(air400.statusCode, 400);
      assert.match(String(air400.safeMessage), /400/);
      assert.match(String(air400.safeMessage), /unsupported_parameter/);
      assert.equal(JSON.stringify(rejected400).includes("test-secret"), false);

      responseStatus = 502;
      responseBody = JSON.stringify({
        type: "error",
        error: {
          type: "transport_error",
          message: "upstream broke with test-secret",
        },
      });
      const failed502 = await connection.prompt({
        sessionId: session.sessionId,
        prompt: [{ type: "text", text: "hello again" }],
        _meta: { "fusion.io/turnId": "turn-502" },
      });
      assert.equal(failed502.stopReason, "end_turn");
      const air502 = (
        failed502._meta as {
          jetbrains?: { air?: { sessionFailure?: Record<string, unknown> } };
        }
      )?.jetbrains?.air?.sessionFailure;
      assert.ok(air502);
      assert.equal(air502.phase, "active");
      assert.equal(air502.category, "upstream_unavailable");
      assert.equal(air502.statusCode, 502);
      assert.match(String(air502.safeMessage), /502/);
      assert.match(String(air502.safeMessage), /transport_error/);
      assert.equal(JSON.stringify(failed502).includes("test-secret"), false);

      const legacyConnection = new ClientSideConnection(
        () =>
          ({
            sessionUpdate() {},
            requestPermission() {
              return { outcome: { outcome: "cancelled" } };
            },
          }) as never,
        ndJsonStream(
          Writable.toWeb(legacyChild.stdin) as WritableStream<Uint8Array>,
          Readable.toWeb(legacyChild.stdout) as ReadableStream<Uint8Array>,
        ),
      );
      await legacyConnection.initialize({
        protocolVersion: PROTOCOL_VERSION,
        clientCapabilities: {},
      });
      await legacyConnection.authenticate({
        methodId: "gateway",
        _meta: {
          gateway: {
            baseUrl: `http://127.0.0.1:${port}`,
            providerName: "anthropic",
            headers: { Authorization: "Bearer test-secret" },
          },
        },
      });
      const legacySession = await legacyConnection.newSession({
        cwd: work,
        mcpServers: [],
      });
      await assert.rejects(
        legacyConnection.prompt({
          sessionId: legacySession.sessionId,
          prompt: [{ type: "text", text: "legacy failure" }],
        }),
        (err: unknown) => {
          const details = (err as { data?: { details?: unknown } })?.data
            ?.details;
          assert.equal(details, "PI_PROVIDER_FAILURE");
          return true;
        },
      );
    } finally {
      child.kill("SIGKILL");
      legacyChild.kill("SIGKILL");
      server.close();
      await rm(work, { recursive: true, force: true });
    }
  },
);

test(
  "real ACP stdio -> native Pi CLI recovers from failed 400 turn and switches protocol/model on loadSession",
  { timeout: 30_000 },
  async () => {
    const requests: Array<{ url: string; model?: unknown }> = [];
    const server = createServer(async (req, res) => {
      let raw = "";
      for await (const chunk of req) raw += chunk;
      const body = JSON.parse(raw) as { model?: unknown };
      requests.push({ url: req.url ?? "", model: body.model });
      if ((req.url ?? "").includes("/messages")) {
        res.writeHead(400, { "content-type": "application/json" });
        res.end(
          JSON.stringify({
            type: "error",
            error: {
              type: "invalid_request_error",
              message: "Model does not support this endpoint",
            },
          }),
        );
        return;
      }
      if ((req.url ?? "").includes("/responses")) {
        res.writeHead(200, {
          "content-type": "text/event-stream",
          connection: "keep-alive",
        });
        const reply = `ok:${String(body.model ?? "")}`;
        for (const data of [
          {
            type: "response.output_item.added",
            item: {
              type: "message",
              id: "r1",
              role: "assistant",
              status: "in_progress",
              content: [],
            },
          },
          {
            type: "response.content_part.added",
            part: { type: "output_text", text: "" },
          },
          { type: "response.output_text.delta", delta: reply },
          {
            type: "response.output_item.done",
            item: {
              type: "message",
              id: "r1",
              role: "assistant",
              status: "completed",
              content: [{ type: "output_text", text: reply }],
            },
          },
          {
            type: "response.completed",
            response: {
              status: "completed",
              usage: {
                input_tokens: 5,
                output_tokens: 2,
                total_tokens: 7,
                input_tokens_details: { cached_tokens: 0 },
              },
            },
          },
        ]) {
          res.write(`data: ${JSON.stringify(data)}\n\n`);
        }
        res.end();
        return;
      }
      res.writeHead(404).end();
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const port = (server.address() as { port: number }).port;

    const work = await mkdtemp(join(tmpdir(), "fusion-pi-acp-handoff-"));
    const agentDir = join(work, "agent");
    await mkdir(agentDir);
    const writeCatalog = async (api: string, modelId: string) => {
      await writeFile(
        join(agentDir, "models.json"),
        JSON.stringify({
          providers: {
            "fusion-development-gateway": {
              baseUrl: `http://127.0.0.1:${port}`,
              api,
              apiKey: "$FUSION_LLM_GATEWAY_API_KEY",
              authHeader: true,
              models: [
                {
                  id: modelId,
                  contextWindow: 1050000,
                  maxTokens: 16384,
                  input: ["text"],
                  reasoning: false,
                },
              ],
            },
          },
        }),
      );
      await writeFile(
        join(agentDir, "settings.json"),
        JSON.stringify({
          defaultProvider: "fusion-development-gateway",
          defaultModel: modelId,
          retry: { enabled: false },
        }),
      );
    };

    const runPhase = async (
      api: string,
      modelId: string,
      resumeSessionId: string | undefined,
      promptText: string,
    ) => {
      await writeCatalog(api, modelId);
      const child = spawn(
        process.execPath,
        ["--import", "tsx", resolve("src/cli.ts")],
        {
          cwd: resolve("."),
          env: {
            ...process.env,
            PI_CODING_AGENT_DIR: agentDir,
            FUSION_PI_CONFIG_SOURCE: "platform",
            FUSION_PI_EXECUTABLE: resolve("../node_modules/.bin/pi"),
            FUSION_PI_MODEL: modelId,
            FUSION_LLM_GATEWAY_API_KEY: "test-secret",
          },
          stdio: ["pipe", "pipe", "pipe"],
        },
      );
      const updates: SessionNotification[] = [];
      const connection = new ClientSideConnection(
        () =>
          ({
            sessionUpdate(value: SessionNotification) {
              updates.push(value);
            },
            requestPermission() {
              return { outcome: { outcome: "cancelled" } };
            },
          }) as never,
        ndJsonStream(
          Writable.toWeb(child.stdin) as WritableStream<Uint8Array>,
          Readable.toWeb(child.stdout) as ReadableStream<Uint8Array>,
        ),
      );
      try {
        await connection.initialize({
          protocolVersion: PROTOCOL_VERSION,
          clientCapabilities: {
            _meta: {
              jetbrains: {
                air: { version: 1, capabilities: ["sessionFailure"] },
              },
            },
          } as never,
        });
        await connection.authenticate({
          methodId: "gateway",
          _meta: {
            gateway: {
              baseUrl: `http://127.0.0.1:${port}`,
              providerName: "fusion-development-gateway",
              headers: { Authorization: "Bearer test-secret" },
            },
          },
        });
        let sessionId = resumeSessionId;
        if (sessionId) {
          await connection.loadSession({
            sessionId,
            cwd: work,
            mcpServers: [],
          });
        } else {
          sessionId = (
            await connection.newSession({ cwd: work, mcpServers: [] })
          ).sessionId;
        }
        const before = updates.length;
        const promptResult = await connection.prompt({
          sessionId,
          prompt: [{ type: "text", text: promptText }],
          _meta: { "fusion.io/turnId": `turn-${modelId}` },
        });
        const text = updates
          .slice(before)
          .filter((u) => u.update.sessionUpdate === "agent_message_chunk")
          .map(
            (u) => (u.update as { content: { text: string } }).content.text,
          )
          .join("");
        return { sessionId, promptResult, text };
      } finally {
        child.kill("SIGKILL");
        await once(child, "exit");
      }
    };

    try {
      const first = await runPhase(
        "anthropic-messages",
        "gpt-6.1-terra",
        undefined,
        "first",
      );
      const failure = (
        first.promptResult._meta as {
          jetbrains?: { air?: { sessionFailure?: Record<string, unknown> } };
        }
      )?.jetbrains?.air?.sessionFailure;
      assert.equal(failure?.category, "provider_rejected");

      const second = await runPhase(
        "openai-responses",
        "gpt-6.1-terra",
        first.sessionId,
        "retry-same-model",
      );
      assert.equal(second.promptResult.stopReason, "end_turn");
      assert.equal(second.text, "ok:gpt-6.1-terra");

      const third = await runPhase(
        "openai-responses",
        "gpt-6.2-sol",
        first.sessionId,
        "switch-model",
      );
      assert.equal(third.promptResult.stopReason, "end_turn");
      assert.equal(third.text, "ok:gpt-6.2-sol");

      assert.deepEqual(requests, [
        { url: "/v1/messages?beta=true", model: "gpt-6.1-terra" },
        { url: "/responses", model: "gpt-6.1-terra" },
        { url: "/responses", model: "gpt-6.2-sol" },
      ]);
    } finally {
      server.close();
      await rm(work, { recursive: true, force: true });
    }
  },
);
