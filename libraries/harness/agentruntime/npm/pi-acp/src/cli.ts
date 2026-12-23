#!/usr/bin/env node
import { AgentSideConnection, ndJsonStream } from "@agentclientprotocol/sdk";
import { Readable, Writable } from "node:stream";
import { PiAcpAgent } from "./agent.js";

const input = Readable.toWeb(process.stdin) as ReadableStream<Uint8Array>;
const output = Writable.toWeb(process.stdout) as WritableStream<Uint8Array>;
let agent: PiAcpAgent;
new AgentSideConnection(
  (connection) => (agent = new PiAcpAgent(connection)),
  ndJsonStream(output, input),
);
const close = () => {
  void agent?.close().finally(() => process.exit(0));
};
process.stdin.once("end", close);
process.once("SIGTERM", close);
process.once("SIGINT", close);
