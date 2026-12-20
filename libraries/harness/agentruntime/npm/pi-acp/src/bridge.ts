import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import { SteeringInbox } from "./steering-inbox.js";
import { randomBytes, timingSafeEqual } from "node:crypto";
import type { AddressInfo } from "node:net";
import type * as acp from "@agentclientprotocol/sdk";
import { McpToolFailure, type McpBundle } from "./mcp.js";
import { toolKind } from "./contracts.js";
import {
  CONTEXT_CATEGORIES,
  type ContextCategory,
  type ContextEstimate,
  type ContextEstimateSnapshot,
} from "./context-breakdown.js";

interface ContextBridgeInput {
  name?: string;
  id?: string;
  input?: Record<string, unknown>;
  estimate?: unknown;
  observedAt?: unknown;
}

// CLI 扩展仅使用带一次性 token 的 loopback 桥。MCP 凭据留在宿主连接，不写本机配置。
export class CliBridge {
  readonly token = randomBytes(32).toString("hex");
  readonly steering = new SteeringInbox(this.token);
  private readonly server;
  private readonly active = new Set<AbortController>();
  mode = "default";
  denied = false;
  interrupted = false;
  // 最近一次模型调用前的上下文估算，由下一条 usage_update 消费。
  contextEstimate?: ContextEstimateSnapshot;
  sessionId = "";
  url = "";

  constructor(
    private readonly connection: acp.AgentSideConnection,
    private readonly mcp: McpBundle,
    private readonly coordinator = false,
  ) {
    this.server = createServer((req, res) => {
      void this.handle(req, res).catch((error: unknown) => {
        if (res.destroyed) return;
        if (error instanceof McpToolFailure) {
          res.writeHead(502, { "content-type": "application/json" });
          res.end(JSON.stringify({ error: { code: error.code } }));
          return;
        }
        if (!res.headersSent) res.writeHead(500);
        res.end();
      });
    });
    // 禁用 Node HTTP Server 默认 300s 请求与响应头超时，允许长等待人工审批。
    this.server.requestTimeout = 0;
    this.server.headersTimeout = 0;
    this.server.keepAliveTimeout = 0;
  }
  async start(): Promise<void> {
    await new Promise<void>((resolve, reject) => {
      this.server.once("error", reject);
      this.server.listen(0, "127.0.0.1", resolve);
    });
    this.url = `http://127.0.0.1:${(this.server.address() as AddressInfo).port}`;
  }
  interrupt(): void {
    this.interrupted = true;
    for (const controller of this.active) controller.abort();
  }
  async close(): Promise<void> {
    this.interrupt();
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server.close(() => resolve()));
  }
  private async handle(
    req: IncomingMessage,
    res: ServerResponse,
  ): Promise<void> {
    const auth = Buffer.from(req.headers.authorization ?? "");
    const expected = Buffer.from(`Bearer ${this.token}`);
    if (auth.length !== expected.length || !timingSafeEqual(auth, expected)) {
      res.writeHead(401);
      res.end();
      return;
    }
    if (req.method === "GET" && req.url === "/tools") {
      this.reply(
        res,
        this.mcp.tools.map(({ name, label, description, parameters }) => ({
          name,
          label,
          description,
          parameters,
        })),
      );
      return;
    }
    if (
      req.method !== "POST" ||
      (req.url !== "/permission" &&
        req.url !== "/tool" &&
        req.url !== "/context" &&
        req.url !== "/steering")
    ) {
      res.writeHead(404);
      res.end();
      return;
    }
    const chunks: Buffer[] = [];
    let size = 0;
    for await (const chunk of req) {
      const value = Buffer.from(chunk);
      size += value.length;
      if (size > 1 << 20) {
        res.writeHead(413);
        res.end();
        return;
      }
      chunks.push(value);
    }
    const input = JSON.parse(Buffer.concat(chunks).toString("utf8")) as ContextBridgeInput;
    if (req.url === "/steering") {
      if (!(await this.steering.observe(input))) {
        res.writeHead(400);
        res.end();
        return;
      }
      this.reply(res, {});
      return;
    }
    if (req.url === "/context") {
      this.contextEstimate = contextEstimateSnapshot(input);
      this.reply(res, {});
      return;
    }
    if (
      typeof input.name !== "string" ||
      !input.input ||
      typeof input.input !== "object"
    ) {
      res.writeHead(400);
      res.end();
      return;
    }
    const abort = new AbortController();
    this.active.add(abort);
    res.once("close", () => abort.abort());
    try {
      if (req.url === "/permission") {
        if (
          !this.sessionId ||
          !this.allowedForCoordinator(input.name) ||
          (this.mode === "plan" && !this.allowedInPlan(input.name))
        ) {
          this.denied = true;
          this.reply(res, { allowed: false });
          return;
        }
        const cancelled = new Promise<undefined>((resolve) =>
          abort.signal.addEventListener("abort", () => resolve(undefined), {
            once: true,
          }),
        );
        let kind = toolKind(input.name, input.input);
        if (
          kind === "other" &&
          this.mcp.tools.some((tool) => tool.name === input.name && tool.mcpReadOnly === true)
        ) {
          kind = "read";
        }
        const response = await Promise.race([
          this.connection.requestPermission({
            sessionId: this.sessionId,
            toolCall: {
              toolCallId: input.id ?? "tool",
              title: input.name,
              kind,
              rawInput: input.input,
            },
            options: [
              {
                optionId: "allow_once",
                name: "Allow once",
                kind: "allow_once",
              },
              { optionId: "reject_once", name: "Reject", kind: "reject_once" },
            ],
          }),
          cancelled,
        ]);
        const allowed =
          !this.interrupted &&
          !abort.signal.aborted &&
          response?.outcome.outcome === "selected" &&
          response.outcome.optionId === "allow_once";
        if (!allowed) {
          if (this.interrupted || abort.signal.aborted) {
            this.interrupted = true;
          } else {
            this.denied = true;
          }
        }
        this.reply(res, { allowed });
      } else {
        if (!this.allowedForCoordinator(input.name) || (this.mode === "plan" && !this.allowedInPlan(input.name))) {
          this.denied = true;
          res.writeHead(403);
          res.end();
          return;
        }
        const tool = this.mcp.tools.find((tool) => tool.name === input.name);
        if (!tool) {
          res.writeHead(404);
          res.end();
          return;
        }
        this.reply(
          res,
          await tool.execute(
            input.id ?? "tool",
            input.input,
            abort.signal,
            undefined,
            {} as never,
          ),
        );
      }
    } finally {
      this.active.delete(abort);
    }
  }
  private allowedInPlan(name: string): boolean {
    return ["read", "grep", "find", "ls", "obs_recall"].includes(name) ||
      this.mcp.tools.some((tool) => tool.name === name && tool.mcpReadOnly === true);
  }
  private allowedForCoordinator(name: string): boolean {
    return !this.coordinator || ["read", "grep", "find", "ls", "obs_recall"].includes(name) ||
      this.mcp.tools.some((tool) => tool.name === name);
  }
  private reply(res: ServerResponse, value: unknown): void {
    if (res.destroyed) return;
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify(value));
  }
}

function contextEstimateSnapshot(input: ContextBridgeInput): ContextEstimateSnapshot | undefined {
  const estimate = contextEstimate(input.estimate);
  if (!estimate) return undefined;
  const validTime = typeof input.observedAt === "string" && Number.isFinite(Date.parse(input.observedAt));
  return { estimate, observedAt: validTime ? new Date(input.observedAt as string).toISOString() : new Date().toISOString() };
}

function contextEstimate(value: unknown): ContextEstimate | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value))
    return undefined;
  const estimate: ContextEstimate = {};
  for (const [category, tokens] of Object.entries(value)) {
    if (
      !(CONTEXT_CATEGORIES as readonly string[]).includes(category) ||
      !Number.isSafeInteger(tokens) ||
      (tokens as number) < 0
    )
      return undefined;
    estimate[category as ContextCategory] = tokens as number;
  }
  return estimate;
}
