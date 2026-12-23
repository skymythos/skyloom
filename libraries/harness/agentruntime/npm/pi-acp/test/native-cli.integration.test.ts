import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "node:http";
import { once } from "node:events";
import { spawn } from "node:child_process";
import { mkdtemp, mkdir, readFile, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { Readable, Writable } from "node:stream";
import {
  ClientSideConnection,
  PROTOCOL_VERSION,
  ndJsonStream,
  type SessionNotification,
} from "@agentclientprotocol/sdk";

function quoted(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}
function gone(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return false;
  } catch {
    return true;
  }
}

test(
  "local ACP uses the selected native CLI, preserves home, bridges MCP, enforces plan and restores exact sessions",
  { timeout: 30_000 },
  async () => {
    const root = await mkdtemp(join(tmpdir(), "fusion-native-pi-"));
    const home = join(root, "home"),
      agentDir = join(home, ".pi", "agent"),
      work = join(root, "work"),
      pidFile = join(root, "pid"),
      environmentFile = join(root, "environment");
    await mkdir(agentDir, { recursive: true });
    await mkdir(work);
    let mcpRequested = false,
      writeRequested = false,
      skillRequested = 0;
    const requests: unknown[] = [];
    const server = createServer(async (req, res) => {
      const buffers: Buffer[] = [];
      for await (const chunk of req) buffers.push(Buffer.from(chunk));
      const body = JSON.parse(Buffer.concat(buffers).toString("utf8"));
      requests.push(body);
      const serialized = JSON.stringify(body);
      let tool: Record<string, unknown> | undefined;
      if (serialized.includes("USE_MCP") && !mcpRequested) {
        mcpRequested = true;
        tool = {
          id: "echo-1",
          type: "function",
          function: {
            name: "mcp_fixture_echo",
            arguments: JSON.stringify({ text: "中文\u2028参数" }),
          },
        };
      }
      if (serialized.includes("PLAN_SKILL") && skillRequested < 3) {
        const path = ["SKILL.md", "references/rules.md", "scripts/check.sh"][skillRequested++];
        tool = {
          id: `skill-${skillRequested}`,
          type: "function",
          function: { name: "mcp_skymythos-platform_system_skill_read__v1", arguments: JSON.stringify({ skillId: "review", path }) },
        };
      }
      if (serialized.includes("PLAN_WRITE") && !writeRequested) {
        writeRequested = true;
        tool = {
          id: "write-1",
          type: "function",
          function: {
            name: "write",
            arguments: JSON.stringify({
              path: join(work, "forbidden.txt"),
              content: "bad",
            }),
          },
        };
      }
      res.writeHead(200, { "content-type": "text/event-stream" });
      const emit = (delta: unknown, finish_reason: unknown) =>
        res.write(
          `data: ${JSON.stringify({ id: "reply", object: "chat.completion.chunk", created: 0, model: "native-model", choices: [{ index: 0, delta, finish_reason }] })}\n\n`,
        );
      if (tool) {
        emit({ role: "assistant", tool_calls: [{ index: 0, ...tool }] }, null);
        emit({}, "tool_calls");
      } else {
        emit({ role: "assistant", content: "native-ok" }, null);
        emit({}, "stop");
      }
      res.end("data: [DONE]\n\n");
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const port = (server.address() as { port: number }).port;
    const config = JSON.stringify({
      providers: {
        native: {
          baseUrl: `http://127.0.0.1:${port}`,
          api: "openai-completions",
          apiKey: "native-user-key",
          models: [
            {
              id: "native-model",
              contextWindow: 8192,
              maxTokens: 256,
              input: ["text"],
              reasoning: true,
            },
          ],
        },
      },
    });
    await writeFile(join(agentDir, "models.json"), config);
    await writeFile(
      join(agentDir, "settings.json"),
      JSON.stringify({
        defaultProvider: "native",
        defaultModel: "native-model",
        sessionDir: "~/custom-session-storage",
      }),
    );
    const wrapper = join(root, "selected-pi");
    await writeFile(
      wrapper,
      `#!/bin/sh\nprintf '%s' "$$" > ${quoted(pidFile)}\nprintf '%s\\n' "$HOME" "$PI_CODING_AGENT_DIR" "\${FUSION_LLM_GATEWAY_API_KEY-unset}" > ${quoted(environmentFile)}\nexec ${quoted(resolve("../node_modules/.bin/pi"))} "$@"\n`,
      { mode: 0o700 },
    );
    const child = spawn(
      process.execPath,
      [
        ...(process.env.FUSION_PI_TEST_COVERAGE_PRELOAD
          ? ["--import", process.env.FUSION_PI_TEST_COVERAGE_PRELOAD]
          : []),
        "--import", "tsx", resolve("src/cli.ts"),
      ],
      {
        env: {
          ...process.env,
          ...(process.env.FUSION_PI_TEST_COVERAGE_DIR
            ? { NODE_V8_COVERAGE: process.env.FUSION_PI_TEST_COVERAGE_DIR }
            : {}),
          HOME: home,
          PI_CODING_AGENT_DIR: agentDir,
          FUSION_PI_EXECUTABLE: wrapper,
          FUSION_PI_CONFIG_SOURCE: "local_cli",
          FUSION_LLM_GATEWAY_API_KEY: "must-not-inherit",
        },
        stdio: ["pipe", "pipe", "pipe"],
      },
    );
    child.stderr.resume();
    const updates: SessionNotification[] = [];
    let permissionCount = 0;
    const connection = new ClientSideConnection(
      () =>
        ({
          sessionUpdate(value: SessionNotification) {
            updates.push(value);
          },
          requestPermission() {
            permissionCount++;
            return { outcome: { outcome: "selected", optionId: "allow_once" } };
          },
        }) as never,
      ndJsonStream(
        Writable.toWeb(child.stdin) as WritableStream<Uint8Array>,
        Readable.toWeb(child.stdout) as ReadableStream<Uint8Array>,
      ),
    );
    const mcp = [
      {
        name: "fixture",
        command: process.execPath,
        args: [resolve("test/mcp-fixture.mjs")],
        env: [],
      },
      {
        name: "skymythos-platform",
        command: process.execPath,
        args: [resolve("test/mcp-plan-fixture.mjs")],
        env: [],
        _meta: { "fusion.io/readOnlyTools": ["system_skill_read__v1"] },
      },
    ];
    let nativePID: number | undefined;
    try {
      const initialized = await connection.initialize({
        protocolVersion: PROTOCOL_VERSION,
        clientCapabilities: {},
      });
      assert.deepEqual(initialized.authMethods, []);
      await assert.rejects(connection.authenticate({ methodId: "gateway" }));
      const session = await connection.newSession({
        cwd: work,
        mcpServers: mcp,
      });
      const thought = session.configOptions?.find(option => option.category === "thought_level");
      assert.ok(thought?.type === "select", "native reasoning models must expose CLI thinking levels");
      const choices = thought.options as Array<{value:string}>;
      assert.ok(choices.some(option => option.value === "off"));
      const applied = await connection.setSessionConfigOption({sessionId:session.sessionId,configId:thought.id,value:"high"});
      assert.equal(applied.configOptions.find(option=>option.id===thought.id)?.currentValue,"high");
      await assert.rejects(connection.setSessionConfigOption({sessionId:session.sessionId,configId:thought.id,value:"invented"}));
      nativePID = Number(await readFile(pidFile, "utf8"));
      assert.deepEqual(
        (await readFile(environmentFile, "utf8")).trim().split("\n"),
        [home, agentDir, "unset"],
      );
      assert.deepEqual(
        await connection.prompt({
          sessionId: session.sessionId,
          prompt: [{ type: "text", text: "USE_MCP" }],
        }),
        { stopReason: "end_turn" },
      );
      assert.equal(permissionCount, 1);
      assert.ok(
        JSON.stringify(requests).includes("seen:中文"),
        "MCP response must return through the native CLI provider request",
      );
      await connection.setSessionMode({
        sessionId: session.sessionId,
        modeId: "plan",
      });
      assert.deepEqual(await connection.prompt({ sessionId: session.sessionId, prompt: [{ type: "text", text: "PLAN_SKILL" }] }), { stopReason: "end_turn" });
      assert.equal(skillRequested, 3);
      assert.equal(permissionCount, 4);
      assert.ok(JSON.stringify(requests).includes("Validate the authorized workspace."));
      assert.ok(JSON.stringify(requests).includes("#!/bin/sh"));
      assert.ok(updates.some(({ update }) => update.sessionUpdate === "tool_call" && (update._meta?.["fusion.io/mcp"] as { server?: string } | undefined)?.server === "skymythos-platform"));
      await assert.rejects(
        connection.prompt({
          sessionId: session.sessionId,
          prompt: [{ type: "text", text: "PLAN_WRITE" }],
        }),
      );
      assert.equal(
        permissionCount,
        4,
        "plan mutations must be denied before ACP approval",
      );
      await assert.rejects(readFile(join(work, "forbidden.txt")), {
        code: "ENOENT",
      });
      const replayBefore = updates.length;
      await connection.loadSession({
        sessionId: session.sessionId,
        cwd: work,
        mcpServers: mcp,
      });
      assert.ok(
        updates
          .slice(replayBefore)
          .some((event) => event.update.sessionUpdate === "user_message_chunk"),
      );
      assert.equal(
        gone(nativePID),
        true,
        "previous CLI process must be reaped during load",
      );
      nativePID = Number(await readFile(pidFile, "utf8"));
      assert.deepEqual(
        await connection.prompt({
          sessionId: session.sessionId,
          prompt: [{ type: "text", text: "continue" }],
        }),
        { stopReason: "end_turn" },
      );
      assert.equal(
        await readFile(join(agentDir, "models.json"), "utf8"),
        config,
      );
      if (process.env.FUSION_PI_TEST_COVERAGE_PRELOAD) {
        const captured = once(child.stderr, "data");
        child.kill("SIGUSR2");
        assert.match(String((await captured)[0]), /FUSION_PI_COVERAGE_WRITTEN/);
      }
      const exited = once(child, "exit");
      child.kill("SIGKILL");
      await exited;
      for (let i = 0; i < 100 && !gone(nativePID); i++)
        await new Promise((resolve) => setTimeout(resolve, 20));
      assert.equal(
        gone(nativePID),
        true,
        "native CLI must exit on ACP host pipe EOF",
      );
    } finally {
      if (child.exitCode === null && child.signalCode === null) {
        const exited = once(child, "exit");
        child.kill("SIGTERM");
        await exited;
      }
      if (nativePID && !gone(nativePID)) {
        try {
          process.kill(-nativePID, "SIGKILL");
        } catch {}
      }
      server.closeAllConnections();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(root, { recursive: true, force: true });
    }
  },
);
