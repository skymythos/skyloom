import { randomUUID } from "node:crypto";
import { encodeSteering, nativeSteeringRefusal, steeringNotReady, steeringControl, steeringDigest, steeringRecord, validateSteering, type SteeringReceipt, type SteeringRecord, type SteeringResult, type NativeSteeringRefusal } from "./steering.js";

interface SteeringTransport {
  isPromptRunning(): boolean;
  steer(message: string): Promise<unknown>;
  steeringControl(message: string): Promise<unknown>;
}

// Native receipts, including restored unknown records, outrank transport acknowledgements.
export class SteeringInbox {
  private readonly records = new Map<string, SteeringRecord>();
  private readonly pending = new Map<string, Promise<SteeringResult>>();
  private readonly attempts = new Map<string, { id: string; refusal?: NativeSteeringRefusal }>();
  constructor(private readonly nonce: string) {}
  onUpdate?: (receipt: SteeringRecord) => Promise<void>;

  knows(inputId: string): boolean { return this.records.has(inputId); }
  async observe(value: unknown): Promise<boolean> {
    const refusal = nativeSteeringRefusal(value);
    if (refusal) return this.observeRefusal(refusal);
    const record = steeringRecord(value);
    if (!record) return false;
    const previous = this.records.get(record.inputId);
    if (previous && (previous.digest !== record.digest || previous.turnId !== record.turnId)) return false;
    if (previous?.state === "delivered" || (previous?.state === "cancelled" && record.state !== "delivered")) return true;
    this.records.set(record.inputId, record);
    await this.onUpdate?.(record);
    return true;
  }
  async query(rpc: SteeringTransport, inputId: string, turnId: string): Promise<SteeringReceipt> {
    const previous = this.records.get(inputId);
    if (previous && previous.turnId !== turnId) throw new Error("PI_STEERING_CONFLICT");
    if (!previous || previous.state === "unknown") {
      try { await rpc.steeringControl(steeringControl(this.nonce, "query", inputId, turnId)); }
      catch { /* A query never enqueues or resolves an uncertain delivery by guessing. */ }
    }
    return this.receipt(inputId);
  }
  async submit(rpc: SteeringTransport, inputId: string, text: string, turnId: string): Promise<SteeringResult> {
    validateSteering(inputId, text);
    const previous = this.records.get(inputId);
    if (previous && (previous.digest !== steeringDigest(text) || previous.turnId !== turnId)) throw new Error("PI_STEERING_CONFLICT");
    const pending = this.pending.get(inputId);
    if (pending) return pending;
    if (previous && previous.state !== "unknown") return this.receipt(inputId);
    if (!rpc.isPromptRunning()) {
      if (previous) return this.receipt(inputId);
      return steeringNotReady(inputId, turnId);
    }
    this.records.set(inputId, previous ?? { inputId, turnId, digest: steeringDigest(text), state: "unknown" });
    const operation = this.deliver(rpc, inputId, text, turnId);
    this.pending.set(inputId, operation);
    try { return await operation; }
    finally { this.pending.delete(inputId); this.attempts.delete(inputId); }
  }
  private observeRefusal(refusal: NativeSteeringRefusal): boolean {
    const record = this.records.get(refusal.inputId);
    const attempt = this.attempts.get(refusal.inputId);
    if (!record || record.state !== "unknown" || record.digest !== refusal.digest || record.turnId !== refusal.turnId || attempt?.id !== refusal.attemptId) return false;
    attempt.refusal = refusal;
    return true;
  }
  private async deliver(rpc: SteeringTransport, inputId: string, text: string, turnId: string): Promise<SteeringResult> {
    const attempt: { id: string; refusal?: NativeSteeringRefusal } = { id: randomUUID() };
    this.attempts.set(inputId, attempt);
    try { await rpc.steer(encodeSteering(inputId, text, this.nonce, turnId, attempt.id)); }
    catch { /* No acknowledgement proves neither rejection nor consumption. */ }
    if (attempt.refusal && this.records.get(inputId)?.state === "unknown") return steeringNotReady(inputId, turnId);
    return this.receipt(inputId);
  }
  private receipt(inputId: string): SteeringReceipt {
    return { inputId, state: this.records.get(inputId)?.state ?? "unknown" };
  }
}
