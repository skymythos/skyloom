import * as acp from "@agentclientprotocol/sdk";
import type { AgentSessionEvent } from "@earendil-works/pi-coding-agent";
import { resolve, join, isAbsolute } from "node:path";
import { fileURLToPath } from "node:url";
import { access, readFile, readdir, stat, realpath } from "node:fs/promises";
import {
  awaitSettledPrompt,
  configOptions,
  MODES,
  promptText,
  toolKind,
} from "./contracts.js";
import { connectMcp, type McpBundle } from "./mcp.js";
import { steeringControl, steeringNotReady } from "./steering.js";
import { PiRpc, type RpcEvent } from "./rpc.js";
import { CliBridge } from "./bridge.js";
import type { ContextEstimateSnapshot } from "./context-breakdown.js";
import { piContextUsage } from "./context-usage.js";
import { projectThinking, type Thinking } from "./thinking.js";
import {
  classifyProviderFailure,
  sessionFailureMeta,
  supportsSessionFailure,
} from "./failure.js";

interface NativeModel {
  provider: string;
  id: string;
  contextWindow?: number;
}
interface NativeState {
  sessionId: string;
  sessionFile?: string;
  model?: NativeModel;
  isStreaming?: boolean;
  thinkingLevel?: string;
}
interface Active {
  rpc: PiRpc;
  bridge: CliBridge;
  mcp: McpBundle;
  cwd: string;
  model: NativeModel;
  modelKeys: string[];
  modelKey: string;
  modelRefs: Map<string, NativeModel>;
  mode: string;
  thinking: Thinking;
  cancelled: boolean;
  turnId?: string;
  lastStopReason?: string;
  lastError?: string;
  notifications: Promise<void>;
  notificationError?: Error;
}
interface ModelCatalog {
  providers?: Record<
    string,
    {
      baseUrl?: string;
      apiKey?: string;
      models?: Array<{
        id?: string;
        contextWindow?: number;
        maxTokens?: number;
      }>;
    }
  >;
}

export class PiAcpAgent implements acp.Agent {
  private readonly sessions = new Map<string, Active>();
  private initialized = false;
  private clientSupportsSessionFailure = false;
  private gateway?: { providerName: string; baseUrl: string; apiKey: string };
  constructor(
    private readonly connection: acp.AgentSideConnection,
    private readonly env = process.env,
  ) {}

  initialize(params: acp.InitializeRequest): acp.InitializeResponse {
    this.initialized = true;
    this.clientSupportsSessionFailure = supportsSessionFailure(
      params.clientCapabilities,
    );
    return {
      protocolVersion:
        params.protocolVersion === acp.PROTOCOL_VERSION
          ? params.protocolVersion
          : acp.PROTOCOL_VERSION,
      agentInfo: { name: "fusion-pi-acp", version: "0.1.0" },
      agentCapabilities: {
        loadSession: true,
        promptCapabilities: {},
        mcpCapabilities: { http: true, sse: true },
        sessionCapabilities: {},
      },
      authMethods: this.local
        ? []
        : [
            {
              id: "gateway",
              name: "Fusion Gateway",
              description: "Frozen provider route supplied by Fusion",
            },
          ],
    };
  }
  authenticate(params: acp.AuthenticateRequest): acp.AuthenticateResponse {
    if (this.local || params.methodId !== "gateway")
      throw new Error("Unsupported authentication method");
    const gateway = params._meta?.gateway as
      | { providerName?: unknown; baseUrl?: unknown; headers?: unknown }
      | undefined;
    const auth =
      gateway && typeof gateway.headers === "object" && gateway.headers
        ? (gateway.headers as Record<string, unknown>).Authorization
        : undefined;
    if (
      !gateway ||
      typeof gateway.providerName !== "string" ||
      typeof gateway.baseUrl !== "string" ||
      typeof auth !== "string" ||
      !auth.startsWith("Bearer ")
    )
      throw new Error("Invalid Fusion gateway authentication payload");
    this.gateway = {
      providerName: gateway.providerName,
      baseUrl: gateway.baseUrl,
      apiKey: auth.slice(7),
    };
    return {};
  }
  async newSession(
    params: acp.NewSessionRequest,
  ): Promise<acp.NewSessionResponse> {
    this.requireInitialized();
    return this.start(params.cwd, params.mcpServers);
  }
  async loadSession(
    params: acp.LoadSessionRequest,
  ): Promise<acp.LoadSessionResponse> {
    this.requireInitialized();
    if (!/^[a-zA-Z0-9_-]{1,128}$/.test(params.sessionId))
      throw new Error("Invalid Pi session ID");
    await this.disposeSession(params.sessionId);
    const response = await this.start(
      params.cwd,
      params.mcpServers,
      params.sessionId,
    );
    try {
      await this.replay(params.sessionId);
    } catch (error) {
      await this.disposeSession(params.sessionId);
      throw error;
    }
    return { configOptions: response.configOptions, modes: response.modes };
  }
  async prompt(params: acp.PromptRequest): Promise<acp.PromptResponse> {
    const active = this.get(params.sessionId);
    if (active.rpc.isPromptRunning()) throw new Error("PI_PROMPT_ALREADY_RUNNING");
    active.turnId = typeof params._meta?.["fusion.io/turnId"] === "string" ? params._meta["fusion.io/turnId"] : undefined;
    active.cancelled = false;
    active.bridge.denied = false;
    active.bridge.interrupted = false;
    active.lastStopReason = undefined;
    active.lastError = undefined;
    try {
      const response = await awaitSettledPrompt(
        () => active.rpc.prompt(promptText(params.prompt)),
        active,
      );
      await active.notifications;
      active.rpc.assertAlive();
      if (active.notificationError) throw new Error("PI_EVENT_DELIVERY_FAILED");
      return response;
    } catch (error) {
      if (active.cancelled || active.bridge.interrupted) return { stopReason: "cancelled" };
      if (active.bridge.denied) throw new Error("PI_PERMISSION_DENIED");
      if (
        active.lastStopReason === "error" &&
        this.clientSupportsSessionFailure &&
        !(
          error instanceof Error &&
          /^PI_[A-Z_]+(?::[a-z_]+)?$/.test(error.message)
        )
      ) {
        await active.notifications.catch(() => {});
        const classified = classifyProviderFailure(active.lastError, [
          this.gateway?.apiKey ?? "",
          this.env.FUSION_LLM_GATEWAY_API_KEY ?? "",
        ]);
        return {
          stopReason: "end_turn",
          _meta: sessionFailureMeta(active.turnId, classified),
        };
      }
      throw new Error(
        error instanceof Error &&
          /^PI_[A-Z_]+(?::[a-z_]+)?$/.test(error.message)
          ? error.message
          : "PI_PROVIDER_FAILURE",
      );
    }
  }
  async extMethod(method: string, params: Record<string, unknown>): Promise<Record<string, unknown>> {
    if (method !== "_fusion/steer") throw acp.RequestError.methodNotFound(method);
    if (typeof params.sessionId !== "string" || typeof params.inputId !== "string" || (params.queryOnly !== true && typeof params.text !== "string") || typeof params.turnId !== "string" || !/^[A-Za-z0-9_-]{1,200}$/.test(params.inputId))
      throw new Error("PI_STEERING_INVALID");
    const active = this.get(params.sessionId);
    if (params.queryOnly !== true && !active.rpc.isPromptRunning() && !active.bridge.steering.knows(params.inputId))
      return { ...steeringNotReady(params.inputId, params.turnId) };
    if (active.turnId !== params.turnId) throw new Error("PI_STEERING_TURN_CHANGED");
    if (active.cancelled && params.queryOnly !== true) throw new Error("PI_STEERING_NOT_RUNNING");
    const receipt = params.queryOnly === true
      ? await active.bridge.steering.query(active.rpc, params.inputId, params.turnId)
      : await active.bridge.steering.submit(active.rpc, params.inputId, params.text as string, params.turnId);
    return { ...receipt };
  }
  async cancel(params: acp.CancelNotification): Promise<void> {
    const active = this.sessions.get(params.sessionId);
    if (!active) return;
    active.cancelled = true;
    active.bridge.interrupt();
    await active.rpc.command("clear_queue");
    await active.rpc.steeringControl(steeringControl(active.bridge.token, "cancel"));
    await active.rpc.command("abort");
    await active.rpc.command("clear_queue");
  }
  async setSessionMode(params: acp.SetSessionModeRequest): Promise<void> {
    if (!MODES.some((mode) => mode.id === params.modeId))
      throw new Error(`Unsupported Pi mode: ${params.modeId}`);
    const active = this.get(params.sessionId);
    active.mode = params.modeId;
    active.bridge.mode = params.modeId;
    await this.emit(params.sessionId, {
      sessionUpdate: "current_mode_update",
      currentModeId: params.modeId,
    });
  }
  async setSessionConfigOption(
    params: acp.SetSessionConfigOptionRequest,
  ): Promise<acp.SetSessionConfigOptionResponse> {
    const active = this.get(params.sessionId);
    if (params.configId === "mode") {
      if (typeof params.value !== "string")
        throw new Error("mode requires a select value");
      await this.setSessionMode({
        sessionId: params.sessionId,
        modeId: params.value,
      });
    } else if (params.configId === "model") {
      const model =
        typeof params.value === "string"
          ? active.modelRefs.get(params.value)
          : undefined;
      if (!model) throw new Error("Unknown Pi model");
      const selected = await active.rpc.command<NativeModel>("set_model", {
        provider: model.provider,
        modelId: model.id,
      });
      if (selected.provider !== model.provider || selected.id !== model.id)
        throw new Error("Pi CLI changed the selected model");
      active.model = selected;
      active.modelKey = params.value as string;
      active.bridge.contextEstimate = undefined;
      active.thinking = await readThinking(active.rpc);
    } else if (params.configId === "thinking_level") {
      const requested = typeof params.value === "string" ? params.value : undefined;
      if (!requested || !active.thinking.levels.includes(requested))
        throw new Error("Unsupported Pi thinking level");
      await active.rpc.command("set_thinking_level", { level: requested });
      active.thinking = await readThinking(active.rpc);
      if (active.thinking.current !== requested)
        throw new Error("Pi CLI did not apply the thinking level");
    } else throw new Error(`Unsupported Pi config option: ${params.configId}`);
    const options = configOptions(
      active.modelKeys,
      active.modelKey,
      active.mode,
      active.thinking,
    );
    await this.emit(params.sessionId, {
      sessionUpdate: "config_option_update",
      configOptions: options,
    });
    return { configOptions: options };
  }

  private get local(): boolean {
    return this.env.FUSION_PI_CONFIG_SOURCE === "local_cli";
  }

  private async start(
    cwd: string,
    servers: acp.McpServer[],
    resume?: string,
  ): Promise<acp.NewSessionResponse> {
    if (resolve(cwd) !== cwd) throw new Error("ACP cwd must be absolute");
    if (
      this.env.FUSION_PI_CONFIG_SOURCE &&
      !["platform", "local_cli"].includes(this.env.FUSION_PI_CONFIG_SOURCE)
    )
      throw new Error("Unknown Pi config source");
    cwd = await realpath(cwd);
    await access(cwd);
    const executable = this.env.FUSION_PI_EXECUTABLE || "pi";
    if (this.local && !isAbsolute(executable))
      throw new Error("Frozen native Pi executable must be absolute");
    const allowed = await this.managedModels();
    const restored = resume ? await this.findSession(cwd, resume) : undefined;
    const mcp = await connectMcp(servers, cwd);
    const bridge = new CliBridge(this.connection, mcp, this.env.FUSION_PROJECT_COORDINATOR === "1");
    let rpc: PiRpc | undefined;
    try {
      await bridge.start();
      const extension = fileURLToPath(
        new URL("./cli-extension.js", import.meta.url),
      );
      // tsx 开发运行使用源文件；生产始终加载编译后的同目录扩展。
      const extensionPath = import.meta.url.endsWith(".ts")
        ? extension.replace(/\.js$/, ".ts")
        : extension;
      const args = [
        "--mode",
        "rpc",
        ...(!this.local ? ["--no-extensions", "--no-approve", "--no-mcp"] : []),
        "--extension",
        extensionPath,
      ];
      if (!this.local)
        args.push("--session-dir", this.defaultSessionDirectory(cwd));
      if (restored) args.push("--session", restored.path);
      if (this.env.FUSION_PI_MODEL) {
        args.push("--model", this.env.FUSION_PI_MODEL);
        const frozen = allowed?.find(
          (model) => model.id === this.env.FUSION_PI_MODEL,
        );
        if (frozen) args.push("--provider", frozen.provider);
      }
      const env: NodeJS.ProcessEnv = {
        ...this.env,
        FUSION_PI_CONFIG_SOURCE: this.local ? "local_cli" : "platform",
        FUSION_PI_BRIDGE_URL: bridge.url,
        FUSION_PI_BRIDGE_TOKEN: bridge.token,
      };
      if (this.local) {
        delete env.FUSION_LLM_GATEWAY_API_KEY;
      }
      let active: Active | undefined;
      rpc = new PiRpc(executable, args, cwd, env, (event) => {
        if (event.type === "extension_ui_request") {
          if (
            typeof event.id === "string" &&
            ![
              "notify",
              "setStatus",
              "setWidget",
              "setTitle",
              "set_editor_text",
            ].includes(String(event.method))
          )
            rpc?.respondUI(event.id, { cancelled: true });
          return;
        }
        if (!active) return;
        const message = event.message as
          | { role?: string; stopReason?: string; errorMessage?: string }
          | undefined;
        let estimate: ContextEstimateSnapshot | undefined;
        if (event.type === "message_end" && message?.role === "assistant") {
          active.lastStopReason = message.stopReason;
          active.lastError = message.errorMessage;
          estimate = bridge.contextEstimate;
          bridge.contextEstimate = undefined;
        }
        const value = active;
        value.notifications = value.notifications
          .then(() =>
            this.forward(
              bridge.sessionId,
              event as unknown as AgentSessionEvent,
              estimate,
            ),
          )
          .catch(() => {
            value.notificationError = new Error("PI_EVENT_DELIVERY_FAILED");
          });
      });
      await rpc.initialized();
      const state = await rpc.command<NativeState>("get_state");
      if (
        !state.sessionId ||
        !state.model ||
        (resume && state.sessionId !== resume)
      )
        throw new Error("Pi CLI returned an invalid session identity");
      if (
        restored &&
        (state.sessionFile !== restored.path ||
          (!this.env.FUSION_PI_MODEL &&
            restored.model &&
            (restored.model.provider !== state.model.provider ||
              restored.model.id !== state.model.id)))
      )
        throw new Error("Pi CLI changed the restored session or model");
      const available = await rpc.command<{ models: NativeModel[] }>(
        "get_available_models",
      );
      const models = available.models.filter(
        (model) =>
          !allowed ||
          allowed.some(
            (ref) => ref.provider === model.provider && ref.id === model.id,
          ),
      );
      if (!models.length || (allowed && models.length !== allowed.length))
        throw new Error("Frozen Pi models are unavailable");
      const refs = new Map<string, NativeModel>();
      for (const model of models) {
        const unique =
          models.filter((other) => other.id === model.id).length === 1;
        refs.set(unique ? model.id : `${model.provider}/${model.id}`, model);
        if (this.local) refs.set(`${model.provider}/${model.id}`, model);
      }
      const frozen = this.env.FUSION_PI_MODEL;
      let selected = state.model;
      if (frozen) {
        const expected = refs.get(frozen);
        if (!expected)
          throw new Error("Frozen Pi model is not available by exact ID");
        if (
          selected.provider !== expected.provider ||
          selected.id !== expected.id
        )
          throw new Error("Pi CLI did not retain the frozen model");
      }
      if (
        !models.some(
          (model) =>
            model.provider === selected.provider && model.id === selected.id,
        )
      ) {
        if (!allowed) throw new Error("Pi CLI selected an unavailable model");
        selected = await rpc.command<NativeModel>("set_model", {
          provider: models[0]!.provider,
          modelId: models[0]!.id,
        });
        if (
          selected.provider !== models[0]!.provider ||
          selected.id !== models[0]!.id
        )
          throw new Error("Pi CLI changed frozen model selection");
      }
      const modelKey =
        frozen ||
        [...refs].find(
          ([key, model]) =>
            model.provider === selected.provider &&
            model.id === selected.id &&
            key === selected.id,
        )?.[0] ||
        `${selected.provider}/${selected.id}`;
      bridge.sessionId = state.sessionId;
      active = {
        rpc,
        bridge,
        mcp,
        cwd,
        model: selected,
        modelKeys: [...refs.keys()],
        modelKey,
        modelRefs: refs,
        mode: "default",
        thinking: await readThinking(rpc),
        cancelled: false,
        notifications: Promise.resolve(),
      };
      bridge.steering.onUpdate = async (receipt) => {
        const value = active!;
        value.notifications = value.notifications.then(() => this.emit(state.sessionId, {
          sessionUpdate: "user_message_chunk",
          content: { type: "text", text: "" },
          _meta: { "fusion.io/steering": { inputId: receipt.inputId, state: receipt.state, turnId: receipt.turnId } },
        })).catch(() => { value.notificationError = new Error("PI_EVENT_DELIVERY_FAILED"); });
        await value.notifications;
      };
      this.sessions.set(state.sessionId, active);
      return {
        sessionId: state.sessionId,
        modes: { currentModeId: "default", availableModes: MODES },
        configOptions: configOptions(
          active.modelKeys,
          active.modelKey,
          active.mode,
          active.thinking,
        ),
      };
    } catch (error) {
      await rpc?.close();
      await bridge.close();
      await mcp.close();
      throw error;
    }
  }

  private async managedModels(): Promise<NativeModel[] | undefined> {
    if (this.local) return undefined;
    const agentDir = this.env.PI_CODING_AGENT_DIR;
    if (!agentDir || !isAbsolute(agentDir))
      throw new Error("Managed Pi agent directory must be absolute");
    const catalog = JSON.parse(
      await readFile(join(agentDir, "models.json"), "utf8"),
    ) as ModelCatalog;
    const refs = Object.entries(catalog.providers ?? {}).flatMap(
      ([provider, value]) =>
        (value.models ?? []).map((model) => {
          if (
            !model.id ||
            !Number.isSafeInteger(model.contextWindow) ||
            model.contextWindow! <= 0 ||
            !Number.isSafeInteger(model.maxTokens) ||
            model.maxTokens! <= 0
          )
            throw new Error("Managed Pi model capabilities are incomplete");
          return {
            provider,
            id: model.id,
            contextWindow: model.contextWindow,
          };
        }),
    );
    if (!refs.length || new Set(refs.map((ref) => ref.id)).size !== refs.length)
      throw new Error("Managed Pi model IDs must be unique");
    if (this.gateway) {
      const provider = catalog.providers?.[this.gateway.providerName];
      const key = provider?.apiKey?.startsWith("$")
        ? provider.apiKey.slice(1)
        : undefined;
      if (
        !provider ||
        provider.baseUrl !== this.gateway.baseUrl ||
        !key ||
        this.env[key] !== this.gateway.apiKey
      )
        throw new Error(
          "Frozen gateway does not match managed Pi configuration",
        );
    }
    return refs;
  }

  private nativeAgentDirectory(): string {
    const value = this.expandHome(
      this.env.PI_CODING_AGENT_DIR || join(this.env.HOME || "", ".pi", "agent"),
    );
    if (!isAbsolute(value)) throw new Error("Native Pi home is unavailable");
    return value;
  }
  private expandHome(value: string): string {
    if (value === "~" || value.startsWith("~/")) {
      if (!this.env.HOME) throw new Error("Native Pi HOME is unavailable");
      return join(this.env.HOME, value.slice(2));
    }
    return value;
  }
  private defaultSessionDirectory(cwd: string): string {
    return join(
      this.nativeAgentDirectory(),
      "sessions",
      `--${cwd.replace(/^[/\\]/, "").replace(/[/\\:]/g, "-")}--`,
    );
  }
  // 与原生 CLI 启动时的 sessionDir 优先级一致，只读取定位字段，不创建 SDK 会话。
  private async sessionDirectory(cwd: string): Promise<string> {
    if (!this.local) return this.defaultSessionDirectory(cwd);
    let configured: unknown;
    for (const path of [
      join(this.nativeAgentDirectory(), "settings.json"),
      join(cwd, ".pi", "settings.json"),
    ]) {
      try {
        const settings = JSON.parse(await readFile(path, "utf8")) as {
          sessionDir?: unknown;
        };
        if (settings.sessionDir !== undefined) configured = settings.sessionDir;
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT")
          throw new Error("Native Pi session settings unavailable");
      }
    }
    const selected = this.env.PI_CODING_AGENT_SESSION_DIR || configured;
    if (!selected) return this.defaultSessionDirectory(cwd);
    if (typeof selected !== "string")
      throw new Error("Native Pi session directory is invalid");
    return resolve(cwd, this.expandHome(selected));
  }

  private async findSession(
    cwd: string,
    id: string,
  ): Promise<{ path: string; model?: NativeModel }> {
    const directory = await this.sessionDirectory(cwd);
    const matches = (await readdir(directory)).filter((name) =>
      name.endsWith(`_${id}.jsonl`),
    );
    if (matches.length !== 1)
      throw new Error("Pi session not found in the requested workspace");
    const path = join(directory, matches[0]!);
    if ((await stat(path)).size > 64 << 20)
      throw new Error("Pi session exceeds metadata budget");
    const entries = (await readFile(path, "utf8"))
      .split("\n")
      .filter(Boolean)
      .map((line) => JSON.parse(line) as Record<string, unknown>);
    const header = entries[0];
    if (header?.type !== "session" || header.id !== id || header.cwd !== cwd)
      throw new Error("Pi session belongs to a different workspace");
    const index = new Map(entries.slice(1).map((entry) => [entry.id, entry]));
    let cursor = entries.at(-1),
      model: NativeModel | undefined;
    const visited = new Set<unknown>();
    while (cursor && cursor.type !== "session") {
      if (visited.has(cursor.id)) throw new Error("Invalid Pi session tree");
      visited.add(cursor.id);
      if (
        cursor.type === "model_change" &&
        typeof cursor.provider === "string" &&
        typeof cursor.modelId === "string"
      ) {
        model = { provider: cursor.provider, id: cursor.modelId };
        break;
      }
      cursor = index.get(cursor.parentId);
    }
    return { path, model };
  }

  private async forward(
    sessionId: string,
    event: AgentSessionEvent,
    estimate?: ContextEstimateSnapshot,
  ): Promise<void> {
    if (
      event.type === "message_update" &&
      event.assistantMessageEvent.type === "text_delta"
    ) {
      await this.emit(sessionId, {
        sessionUpdate: "agent_message_chunk",
        content: { type: "text", text: event.assistantMessageEvent.delta },
      });
    } else if (event.type === "tool_execution_start") {
      const identity = this.get(sessionId).mcp.tools.find((tool) => tool.name === event.toolName)?.mcpIdentity;
      await this.emit(sessionId, {
        sessionUpdate: "tool_call",
        ...(identity ? { _meta: { "fusion.io/mcp": identity } } : {}),
        toolCallId: event.toolCallId,
        title: event.toolName,
        status: "in_progress",
        kind: toolKind(event.toolName, event.args),
        rawInput: event.args,
      });
    } else if (event.type === "tool_execution_update") {
      await this.emit(sessionId, {
        sessionUpdate: "tool_call_update",
        toolCallId: event.toolCallId,
        status: "in_progress",
        rawOutput: event.partialResult,
      });
    } else if (event.type === "tool_execution_end") {
      await this.emit(sessionId, {
        sessionUpdate: "tool_call_update",
        toolCallId: event.toolCallId,
        status: event.isError ? "failed" : "completed",
        rawOutput: event.result,
      });
    } else if (event.type === "message_end" && "usage" in event.message) {
      const active = this.get(sessionId);
      const usage = event.message.usage;
      const update = usage && piContextUsage(usage, active.model.contextWindow, estimate);
      if (update) await this.emit(sessionId, update);
    }
  }

  private emit(sessionId: string, update: acp.SessionUpdate): Promise<void> {
    return this.connection.sessionUpdate({ sessionId, update });
  }
  private async replay(sessionId: string): Promise<void> {
    const result = await this.get(sessionId).rpc.command<{
      messages: Array<{
        role: string;
        content: string | Array<{ type: string; text?: string }>;
      }>;
    }>("get_messages");
    for (const message of result.messages) {
      if (message.role !== "user" && message.role !== "assistant") continue;
      const content =
        typeof message.content === "string"
          ? message.content
          : message.content
              .filter((part) => part.type === "text")
              .map((part) => part.text ?? "")
              .join("");
      if (content)
        await this.emit(sessionId, {
          sessionUpdate:
            message.role === "user"
              ? "user_message_chunk"
              : "agent_message_chunk",
          content: { type: "text", text: content },
        });
    }
  }
  private get(id: string): Active {
    const value = this.sessions.get(id);
    if (!value) throw new Error("Unknown Pi session");
    return value;
  }
  private requireInitialized(): void {
    if (!this.initialized)
      throw new Error("ACP initialize must be called first");
  }
  private async disposeSession(id: string): Promise<void> {
    const active = this.sessions.get(id);
    if (!active) return;
    this.sessions.delete(id);
    active.bridge.interrupt();
    await active.rpc.close();
    await active.bridge.close();
    await active.mcp.close();
  }
  async close(): Promise<void> {
    await Promise.all(
      [...this.sessions.keys()].map((id) => this.disposeSession(id)),
    );
  }
}

async function readThinking(rpc: PiRpc): Promise<Thinking> {
  const state = await rpc.command<NativeState>("get_state");
  const { levels } = await rpc.command<{ levels: unknown }>("get_available_thinking_levels");
  return projectThinking(state.thinkingLevel ?? "off", levels);
}
