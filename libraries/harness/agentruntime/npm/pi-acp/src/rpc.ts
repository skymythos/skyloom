import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { StringDecoder } from "node:string_decoder";

export type RpcEvent = Record<string, unknown>;
interface Pending {
  resolve(value: unknown): void;
  reject(error: Error): void;
  timer: NodeJS.Timeout;
}

// PiRpc 只拥有原生 CLI 子进程与 JSONL 传输；不在宿主创建 Agent 或调用模型。
export class PiRpc {
  private readonly child: ChildProcessWithoutNullStreams;
  private readonly pending = new Map<string, Pending>();
  private sequence = 0;
  private failure?: Error;
  private settlement?: { resolve(): void; reject(error: Error): void };
  private readyResolve!: () => void;
  private readyReject!: (error: Error) => void;
  private readyTimer?: NodeJS.Timeout;
  private readonly ready: Promise<void>;
  private closing = false;
  private stopping?: Promise<void>;
  private agentStarted = false;

  constructor(
    executable: string,
    args: string[],
    cwd: string,
    env: NodeJS.ProcessEnv,
    private readonly onEvent: (event: RpcEvent) => void,
  ) {
    this.ready = new Promise((resolve, reject) => {
      this.readyResolve = resolve;
      this.readyReject = reject;
    });
    void this.ready.catch(() => {});
    this.readyTimer = setTimeout(
      () => this.fail(new Error("PI_CLI_GOVERNANCE_NOT_READY")),
      30_000,
    );
    this.child = spawn(executable, args, {
      cwd,
      env,
      stdio: ["pipe", "pipe", "pipe"],
      detached: process.platform !== "win32",
    });
    // CLI stderr 可能包含本机 provider 信息；只消费，不转发到 ACP 错误或控制平面。
    this.child.stderr.resume();
    const decoder = new StringDecoder("utf8");
    let buffered = "";
    this.child.stdout.on("data", (chunk: Buffer) => {
      buffered += decoder.write(chunk);
      if (Buffer.byteLength(buffered) > 12 << 20) {
        this.fail(new Error("PI_RPC_RESPONSE_TOO_LARGE"));
        return;
      }
      let newline: number;
      while ((newline = buffered.indexOf("\n")) >= 0) {
        const line = buffered.slice(0, newline);
        buffered = buffered.slice(newline + 1);
        if (!line.trim()) continue;
        try {
          this.receive(JSON.parse(line) as RpcEvent);
        } catch {
          this.fail(new Error("PI_RPC_INVALID_JSON"));
          return;
        }
      }
    });
    this.child.on("error", () => this.fail(new Error("PI_CLI_START_FAILED")));
    this.child.on("exit", () => {
      if (!this.closing) this.fail(new Error("PI_CLI_EXITED"));
    });
    this.child.stdin.on("error", () => {
      if (!this.closing) this.fail(new Error("PI_RPC_INPUT_CLOSED"));
    });
  }

  async initialized(): Promise<void> {
    await this.ready;
    this.assertAlive();
  }

  command<T = unknown>(
    type: string,
    fields: Record<string, unknown> = {},
    timeoutMs = 30_000,
  ): Promise<T> {
    return this.sendCommand<T>(type, fields, timeoutMs, true);
  }

  isPromptRunning(): boolean {
    return this.settlement !== undefined && !this.failure && !this.closing;
  }

  steer(message: string, timeoutMs = 30_000): Promise<unknown> {
    if (!this.isPromptRunning()) throw new Error("PI_STEERING_NOT_RUNNING");
    return this.sendCommand("steer", { message }, timeoutMs, false);
  }

  steeringControl(message: string): Promise<unknown> {
    return this.sendCommand("steer", { message }, 30_000, false);
  }

  private sendCommand<T>(type: string, fields: Record<string, unknown>, timeoutMs: number, fatalTimeout: boolean): Promise<T> {
    this.assertAlive();
    const id = `fusion-${++this.sequence}`;
    return new Promise<T>((resolve, reject) => {
      const timer = setTimeout(() => {
        const error = new Error(`PI_RPC_TIMEOUT:${type}`);
        if (fatalTimeout) this.fail(error);
        else {
          this.pending.delete(id);
          reject(error);
        }
      }, timeoutMs);
      this.pending.set(id, {
        resolve: (data) => resolve(data as T),
        reject,
        timer,
      });
      this.child.stdin.write(JSON.stringify({ ...fields, type, id }) + "\n");
    });
  }

  async prompt(message: string): Promise<void> {
    this.assertAlive();
    if (this.settlement) throw new Error("PI_PROMPT_ALREADY_RUNNING");
    this.agentStarted = false;
    const settled = new Promise<void>((resolve, reject) => {
      this.settlement = { resolve, reject };
    });
    // 先安装 waiter，避免 agent_settled 比 prompt response 更早抵达。两者均成功才结束。
    try {
      const accepted = this.command("prompt", { message }).then(async () => {
        if (!this.agentStarted) {
          const state = await this.command<{
            isStreaming?: boolean;
            isCompacting?: boolean;
            pendingMessageCount?: number;
          }>("get_state");
          if (
            !this.agentStarted &&
            !state.isStreaming &&
            !state.isCompacting &&
            !state.pendingMessageCount
          )
            this.settlement?.resolve();
        }
      });
      await Promise.all([accepted, settled]);
      const state = await this.command<{
        isStreaming?: boolean;
        isCompacting?: boolean;
        pendingMessageCount?: number;
      }>("get_state");
      if (state.isStreaming || state.isCompacting || state.pendingMessageCount)
        throw new Error("PI_CLI_NOT_SETTLED");
    } catch (error) {
      this.fail(error instanceof Error ? error : new Error("PI_PROMPT_FAILED"));
      throw error;
    } finally {
      this.settlement = undefined;
    }
    this.assertAlive();
  }

  respondUI(id: string, value: Record<string, unknown>): void {
    this.assertAlive();
    this.child.stdin.write(
      JSON.stringify({ type: "extension_ui_response", id, ...value }) + "\n",
    );
  }

  assertAlive(): void {
    if (this.failure) throw this.failure;
    if (this.closing) throw new Error("PI_CLI_CLOSED");
  }

  async close(): Promise<void> {
    this.closing = true;
    this.fail(new Error("PI_CLI_CLOSED"));
    await this.stop();
  }

  private stop(): Promise<void> {
    if (this.stopping) return this.stopping;
    this.stopping = new Promise<void>((resolve) => {
      if (!this.child?.pid) {
        resolve();
        return;
      }
      const signal = (kind: NodeJS.Signals) => {
        try {
          if (process.platform !== "win32" && this.child.pid)
            process.kill(-this.child.pid, kind);
          else this.child.kill(kind);
        } catch {
          /* Process already exited. */
        }
      };
      if (this.child.exitCode !== null || this.child.signalCode !== null) {
        signal("SIGKILL");
        resolve();
        return;
      }
      const timer = setTimeout(() => signal("SIGKILL"), 1_000);
      this.child.once("close", () => {
        clearTimeout(timer);
        signal("SIGKILL");
        resolve();
      });
      this.child.stdin.end();
      signal("SIGTERM");
    });
    return this.stopping;
  }

  private receive(event: RpcEvent): void {
    if (event.type === "response") {
      const id = typeof event.id === "string" ? event.id : "";
      const pending = this.pending.get(id);
      if (!pending) return;
      this.pending.delete(id);
      clearTimeout(pending.timer);
      if (event.success !== true)
        pending.reject(
          new Error(`PI_RPC_FAILED:${String(event.command ?? "command")}`),
        );
      else pending.resolve(event.data);
      return;
    }
    if (event.type === "extension_error") {
      this.fail(new Error("PI_CLI_EXTENSION_FAILED"));
      return;
    }
    if (
      event.type === "extension_ui_request" &&
      event.method === "notify" &&
      event.message === "fusion_acp_bridge_ready"
    ) {
      clearTimeout(this.readyTimer);
      this.readyResolve();
      return;
    }
    if (event.type === "agent_start") this.agentStarted = true;
    this.onEvent(event);
    if (event.type === "agent_settled") this.settlement?.resolve();
  }

  private fail(error: Error): void {
    if (this.failure) return;
    this.failure = error;
    clearTimeout(this.readyTimer);
    this.readyReject(error);
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timer);
      pending.reject(error);
    }
    this.pending.clear();
    this.settlement?.reject(error);
    void this.stop();
  }
}
