import { createHash } from "node:crypto";
import type { ContextWithSystemEvent, ExtensionAPI, ExtensionContext, InputEvent } from "@earendil-works/pi-coding-agent";

export type SteeringState = "accepted" | "delivered" | "unknown" | "cancelled";
export interface SteeringReceipt { inputId: string; state: SteeringState }
export interface SteeringRecord extends SteeringReceipt { digest: string; turnId: string }
export interface SteeringRefusal { inputId: string; turnId: string; state: "not_ready"; code: "prompt_not_ready"; unsubmitted: true }
export interface NativeSteeringRefusal extends SteeringRefusal { digest: string; attemptId: string }
export type SteeringResult = SteeringReceipt | SteeringRefusal;
export function steeringNotReady(inputId: string, turnId: string): SteeringRefusal {
  return { inputId, turnId, state: "not_ready", code: "prompt_not_ready", unsubmitted: true };
}
export function nativeSteeringRefusal(value: unknown): NativeSteeringRefusal | undefined {
  if (!value || typeof value !== "object") return;
  const r = value as Partial<NativeSteeringRefusal>;
  if (r.state !== "not_ready" || r.code !== "prompt_not_ready" || r.unsubmitted !== true) return;
  if (typeof r.inputId !== "string" || !/^[A-Za-z0-9_-]{1,200}$/.test(r.inputId) || typeof r.turnId !== "string" || !/^[A-Za-z0-9_-]{1,200}$/.test(r.turnId)) return;
  if (typeof r.digest !== "string" || !/^[a-f0-9]{64}$/.test(r.digest) || typeof r.attemptId !== "string" || !/^[A-Za-z0-9_-]{1,200}$/.test(r.attemptId)) return;
  return r as NativeSteeringRefusal;
}
const customType = "fusion.steering";
const prefix = "FUSION_STEERING_V1:";
type Report = (path: string, value: unknown) => Promise<unknown>;
interface Envelope { inputId: string; text: string; nonce: string; turnId: string; attemptId: string; operation?: string }

export function encodeSteering(inputId: string, text: string, nonce: string, turnId: string, attemptId = inputId): string {
  validateSteering(inputId, text);
  return prefix + JSON.stringify({ inputId, text, nonce, turnId, attemptId });
}
export function steeringControl(nonce: string, operation: "cancel" | "query", inputId?: string, turnId?: string): string {
  return prefix + JSON.stringify({ nonce, operation, inputId, turnId });
}
export function validateSteering(inputId: unknown, text: unknown): asserts inputId is string {
  if (typeof inputId !== "string" || !/^[A-Za-z0-9_-]{1,200}$/.test(inputId) || typeof text !== "string" || !text.trim() || Buffer.byteLength(text) > 1 << 20)
    throw new Error("PI_STEERING_INVALID");
}
export function steeringDigest(text: string): string {
  return createHash("sha256").update(text).digest("hex");
}
export function steeringRecord(value: unknown): SteeringRecord | undefined {
  if (!value || typeof value !== "object") return;
  const r = value as Partial<SteeringRecord>;
  if (typeof r.inputId === "string" && /^[A-Za-z0-9_-]{1,200}$/.test(r.inputId) && typeof r.turnId === "string" && /^[A-Za-z0-9_-]{1,200}$/.test(r.turnId) && typeof r.digest === "string" && /^[a-f0-9]{64}$/.test(r.digest) && ["accepted", "delivered", "unknown", "cancelled"].includes(r.state ?? ""))
    return r as SteeringRecord;
}

// The native session journal is authoritative: uncertain prior delivery is never enqueued again.
class NativeSteering {
  private readonly records = new Map<string, SteeringRecord>();
  constructor(private readonly pi: ExtensionAPI, private readonly report: Report, private readonly nonce: string) {}
  register(): void {
    this.pi.on("session_start", async (_event, ctx) => this.restore(ctx));
    this.pi.on("input", async (event, ctx) => this.input(event, ctx));
    this.pi.on("context_with_system", async (event) => this.observeContext(event));
    this.pi.on("agent_end", async () => this.finishPending("unknown"));
  }
  private save(record: SteeringRecord): void {
    this.pi.appendEntry(customType, record);
    this.records.set(record.inputId, record);
  }
  private notify(record: SteeringRecord | NativeSteeringRefusal): Promise<unknown> {
    return this.report("/steering", record).catch(() => {});
  }
  private async restore(ctx: ExtensionContext): Promise<void> {
    this.records.clear();
    for (const entry of ctx.sessionManager.getEntries()) {
      if (entry.type !== "custom" || entry.customType !== customType) continue;
      const record = steeringRecord(entry.data);
      if (record) this.records.set(record.inputId, record);
    }
    await this.finishPending("unknown");
    for (const record of this.records.values()) await this.notify(record);
  }
  private decode(event: InputEvent): Envelope | undefined {
    if (event.source !== "rpc" || !event.text.startsWith(prefix)) return;
    try {
      const input = JSON.parse(event.text.slice(prefix.length)) as Envelope | null;
      if (input?.nonce === this.nonce) return input;
    } catch { /* Ordinary user text cannot forge a control envelope. */ }
  }
  private async input(event: InputEvent, ctx: ExtensionContext): Promise<{ action: "handled" } | undefined> {
    const input = this.decode(event);
    if (!input) return;
    if (input.operation === "cancel") await this.finishPending("cancelled");
    else if (input.operation === "query") {
      const record = this.records.get(input.inputId);
      if (record?.turnId === input.turnId) await this.notify(record);
    } else await this.enqueue(input, event.streamingBehavior === "steer" && !ctx.isIdle());
    return { action: "handled" };
  }
  private async enqueue(input: Envelope, running: boolean): Promise<void> {
    validateSteering(input.inputId, input.text);
    if (!/^[A-Za-z0-9_-]{1,200}$/.test(input.turnId ?? "")) throw new Error("PI_STEERING_INVALID");
    const digest = steeringDigest(input.text);
    const previous = this.records.get(input.inputId);
    if (previous) {
      if (previous.digest !== digest || previous.turnId !== input.turnId) throw new Error("PI_STEERING_CONFLICT");
      await this.notify(previous);
      return;
    }
    if (!running) {
      if (!/^[A-Za-z0-9_-]{1,200}$/.test(input.attemptId ?? "")) throw new Error("PI_STEERING_INVALID");
      await this.notify({ ...steeringNotReady(input.inputId, input.turnId), digest, attemptId: input.attemptId });
      return;
    }
    const record: SteeringRecord = { inputId: input.inputId, turnId: input.turnId, digest, state: "unknown" };
    this.save(record);
    this.pi.sendMessage({ customType, content: input.text, display: false, details: { inputId: input.inputId } }, { deliverAs: "steer" });
    const accepted: SteeringRecord = { ...record, state: "accepted" };
    this.save(accepted);
    await this.notify(accepted);
  }
  private async observeContext(event: ContextWithSystemEvent): Promise<void> {
    for (const message of event.messages) {
      if (message.role !== "custom" || message.customType !== customType) continue;
      const id = (message.details as { inputId?: string } | undefined)?.inputId;
      const record = id ? this.records.get(id) : undefined;
      if (!record || record.state === "delivered" || typeof message.content !== "string" || steeringDigest(message.content) !== record.digest) continue;
      const delivered: SteeringRecord = { ...record, state: "delivered" };
      this.save(delivered);
      await this.notify(delivered);
    }
  }
  private async finishPending(state: "unknown" | "cancelled"): Promise<void> {
    for (const record of this.records.values()) {
      if (record.state !== "accepted") continue;
      const terminal: SteeringRecord = { ...record, state };
      this.save(terminal);
      await this.notify(terminal);
    }
  }
}
export function registerSteering(pi: ExtensionAPI, report: Report, nonce: string): void {
  new NativeSteering(pi, report, nonce).register();
}
