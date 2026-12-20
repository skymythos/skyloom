import { useI18n } from "./use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { AlertTriangle, LoaderCircle, TerminalSquare } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";

const terminalSubprotocol = "fusion.terminal.v1";

type ClientFrame =
  | { type: "hello"; version: "1"; lastSeq: number; cols: number; rows: number }
  | { type: "input"; data: string }
  | { type: "resize"; cols: number; rows: number }
  | { type: "ack"; seq: number };

type ServerFrame =
  | { type: "output"; seq: number; data: string }
  | { type: "exit"; seq: number; code: number; signal?: string }
  | { type: "error"; errorCode?: string; code?: string; message: string };

interface TerminalStatus {
  kind: "connecting" | "connected" | "exited" | "error";
  message?: unknown;
}

export interface SandboxTerminalProps {
  /** Task terminal authorization URL returned by createSandboxAccess. */
  launchURL?: string;
  /** Same-origin development-environment terminal WebSocket path or URL. */
  directWebSocketURL?: string;
  /** Connect explicitly after a transient CLI terminal disconnects. */
  reconnect?: boolean;
  ariaLabel: string;
  className?: string;
}

export function SandboxTerminal({ launchURL, directWebSocketURL, reconnect = true, ariaLabel, className }: SandboxTerminalProps) { const { t, formatError } = useI18n();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const lastSequence = useRef(0);
  const retryRef = useRef<() => void>(() => {});
  const [hasConnected, setHasConnected] = useState(false);
  const [status, setStatus] = useState<TerminalStatus>({ kind: "connecting" });

  useEffect(() => {
    const host = hostRef.current;
    if (!host || (!launchURL && !directWebSocketURL)) return;
    setStatus({ kind: "connecting" });
    setHasConnected(false);
    lastSequence.current = 0;

    let disposed = false;
    let socket: WebSocket | undefined;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
    let websocketURL: string | undefined;
    let reconnectAttempt = 0;
    let helloSent = false;
    let connectionTimer: ReturnType<typeof setTimeout> | undefined;
    const exited = { current: false };
    const terminal = new Terminal({ cursorBlink: true, convertEol: true, fontFamily: '"JetBrains Mono", "SFMono-Regular", Consolas, monospace', fontSize: 13, theme: { background: "#111318", foreground: "#e8edf5" } });
    const fit = new FitAddon();
    terminal.loadAddon(fit);
    terminal.open(host);
    terminal.focus();

    const send = (frame: ClientFrame) => {
      if (helloSent && socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(frame));
    };
    const fitTerminal = () => {
      const dimensions = fit.proposeDimensions();
      if (!dimensions || !Number.isFinite(dimensions.cols) || !Number.isFinite(dimensions.rows)) return;
      const cols = Math.max(2, Math.min(1000, dimensions.cols));
      const rows = Math.max(2, Math.min(1000, dimensions.rows));
      if (terminal.cols !== cols || terminal.rows !== rows) terminal.resize(cols, rows);
    };
    const resize = () => {
      fitTerminal();
      if (terminal.cols > 0 && terminal.rows > 0) send({ type: "resize", cols: terminal.cols, rows: terminal.rows });
    };
    const resizeObserver = new ResizeObserver(resize);
    resizeObserver.observe(host);
    const input = terminal.onData((data: string) => send({ type: "input", data: encodeBase64(data) }));

    const connect = async () => {
      try {
        websocketURL ??= directWebSocketURL ? toWebSocketURL(directWebSocketURL) : await exchangeLaunchURL(launchURL!);
        if (disposed) return;
        helloSent = false;
        const connection = new WebSocket(websocketURL, terminalSubprotocol);
        socket = connection;
        connectionTimer = setTimeout(() => {
          if (disposed || socket !== connection || helloSent) return;
          socket = undefined;
          connection.close();
          setStatus({ kind: "error", message: new LocalizedError("catalog.sandboxTerminal.terminalConnectionTimedOutReconnect") });
        }, 10_000);
        socket.onopen = () => {
          if (disposed || socket !== connection) return;
          clearTimeout(connectionTimer);
          reconnectAttempt = 0;
          fitTerminal();
          connection.send(JSON.stringify({ type: "hello", version: "1", lastSeq: lastSequence.current, cols: terminal.cols, rows: terminal.rows }));
          helloSent = true;
          terminal.focus();
          setHasConnected(true);
          setStatus({ kind: "connected" });
        };
        socket.onmessage = (event) => {
          if (disposed || socket !== connection) return;
          if (typeof event.data !== "string") return;
          let frame: ServerFrame;
          try {
            frame = JSON.parse(event.data) as ServerFrame;
          } catch {
            return;
          }
          if (frame.type === "output") {
            if (!Number.isSafeInteger(frame.seq) || frame.seq <= lastSequence.current) return;
            terminal.write(decodeBase64(frame.data), () => {
              lastSequence.current = frame.seq;
              send({ type: "ack", seq: frame.seq });
            });
          } else if (frame.type === "exit") {
            lastSequence.current = Math.max(lastSequence.current, frame.seq);
            exited.current = true;
            setStatus({ kind: "exited", message: frame.signal ? new LocalizedError("catalog.sandboxTerminal.processExited", { value0: frame.signal }) : new LocalizedError("catalog.sandboxTerminal.processExitedCode", { value0: String(frame.code) }) });
            socket?.close();
          } else if (frame.type === "error") {
            setStatus({ kind: "error", message: { code: frame.errorCode || frame.code } });
          }
        };
        socket.onerror = () => { /* onclose owns reconnect and user-visible state. */ };
        socket.onclose = (event) => {
          if (disposed || socket !== connection || exited.current) return;
          helloSent = false;
          clearTimeout(connectionTimer);
          if (event.code === 1008) {
            setStatus({ kind: "error", message: new LocalizedError("catalog.sandboxTerminal.theTerminalLeaseExpiredRefreshAndTryAgain") });
            return;
          }
          if (!reconnect) {
            setStatus({ kind: "error", message: new LocalizedError("catalog.sandboxTerminal.terminalDisconnectedReconnect") });
            return;
          }
          setStatus({ kind: "connecting", message: new LocalizedError("catalog.sandboxTerminal.reconnectingTerminal") });
          reconnectAttempt += 1;
          if (reconnectAttempt > 5) {
            setStatus({ kind: "error", message: new LocalizedError("catalog.sandboxTerminal.terminalDisconnectedReconnect") });
            return;
          }
          reconnectTimer = setTimeout(() => { void connect(); }, Math.min(500 * 2 ** (reconnectAttempt - 1), 5000));
        };
      } catch (error) {
        if (!disposed) setStatus({ kind: "error", message: error });
      }
    };
    retryRef.current = () => {
      clearTimeout(reconnectTimer);
      clearTimeout(connectionTimer);
      const previous = socket;
      socket = undefined;
      helloSent = false;
      previous?.close();
      reconnectAttempt = 0;
      if (!reconnect) {
        lastSequence.current = 0;
        terminal.reset();
      }
      setStatus({ kind: "connecting", message: new LocalizedError("catalog.sandboxTerminal.reconnectingTerminal") });
      void connect();
    };
    void connect();

    return () => {
      disposed = true;
      input.dispose();
      resizeObserver.disconnect();
      if (reconnectTimer) clearTimeout(reconnectTimer);
      clearTimeout(connectionTimer);
      retryRef.current = () => {};
      socket?.close();
      terminal.dispose();
    };
  }, [directWebSocketURL, launchURL, reconnect]);

  return <section className={cn("relative h-full min-h-0 w-full flex-1 overflow-hidden rounded-lg border border-[#30363d] bg-[#111318]", className)} aria-label={ariaLabel}>
    <div ref={hostRef} className="absolute inset-2.5 box-border overflow-hidden [&_.xterm]:h-full" />
    <TerminalState status={status} hasConnected={hasConnected} onRetry={() => retryRef.current()} />
  </section>;
}

function TerminalState({ status, hasConnected, onRetry }: { status: TerminalStatus; hasConnected: boolean; onRetry: () => void }) { const { t, formatError } = useI18n();
  if (status.kind === "connected") return null;
  const Icon = status.kind === "connecting" ? LoaderCircle : status.kind === "error" ? AlertTriangle : TerminalSquare;
  return <div className={cn("absolute flex flex-wrap items-center justify-center gap-2 bg-[#111318] p-3 text-sm text-[#c8d1dd]", hasConnected ? "inset-x-0 top-0 border-b border-[#30363d]" : "inset-0", status.kind === "error" && "text-red-200", status.kind === "exited" && "text-slate-300")} role={status.kind === "error" ? "alert" : "status"}><Icon size={18} className={status.kind === "connecting" ? "animate-spin shrink-0" : "shrink-0"} /><span>{status.kind === "connecting" ? status.message ? formatError(status.message) : t("catalog.sandboxTerminal.connectingTerminal") : formatError(status.message)}</span>{status.kind === "error" && <Button variant="outline" size="sm" onClick={onRetry}>{t("catalog.sandboxTerminal.reconnect")}</Button>}</div>;
}

async function exchangeLaunchURL(launchURL: string): Promise<string> {
  const launch = new URL(launchURL, window.location.href);
  const values = new URLSearchParams(launch.hash.slice(1));
  const token = values.get("token");
  const app = values.get("app");
  const target = values.get("target") ?? "";
  if (!token || !app) throw new LocalizedError("catalog.sandboxTerminal.invalidTerminalAuthorization");
  const response = await fetch(new URL("/_session", launch.origin), { method: "POST", credentials: "include", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ token, app, target }) });
  if (!response.ok) throw new LocalizedError("catalog.sandboxTerminal.terminalAuthorizationExpiredRefreshAndTryAgain");
  const result = await response.json() as { path?: string };
  if (!result.path || !result.path.startsWith("/")) throw new LocalizedError("catalog.sandboxTerminal.invalidTerminalConnectionUrl");
  return toWebSocketURL(new URL(`${result.path}ws`, launch.origin).toString());
}

function toWebSocketURL(value: string): string {
  const url = new URL(value, window.location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  return url.toString();
}

function encodeBase64(value: string): string {
  const bytes = new TextEncoder().encode(value);
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary);
}

function decodeBase64(value: string): Uint8Array {
  const binary = atob(value);
  return Uint8Array.from(binary, (character) => character.charCodeAt(0));
}
