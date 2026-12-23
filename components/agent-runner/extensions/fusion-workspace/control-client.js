"use strict";

const http = require("node:http");

/**
 * ProjectIDEControlClient keeps the per-code-server credential at the Extension
 * Host boundary. Node's HTTP parser handles chunked replies; the client bounds
 * time and response size so a broken local control service cannot pin the host.
 */
class ProjectIDEControlClient {
  constructor({ socketPath, token, timeoutMs = 5_000, maxResponseBytes = 64 * 1024, requestImpl = http.request }) {
    this.socketPath = socketPath;
    this.token = token;
    this.timeoutMs = timeoutMs;
    this.maxResponseBytes = maxResponseBytes;
    this.requestImpl = requestImpl;
  }

  configured() {
    return Boolean(this.socketPath && this.token);
  }

  commands(clientId, after, options) {
    return this.request("GET", `/clients/${encodeURIComponent(clientId)}/commands?after=${after}`, undefined, options);
  }

  event(clientId, event, options) {
    return this.request("POST", `/clients/${encodeURIComponent(clientId)}/events`, event, options);
  }

  request(method, path, body, { signal } = {}) {
    if (!this.configured()) return Promise.reject(new Error("Fusion project IDE control is unavailable"));
    return new Promise((resolve, reject) => {
      let settled = false;
      const finish = (error, value) => {
        if (settled) return;
        settled = true;
        if (error) reject(error); else resolve(value);
      };
      const encoded = body === undefined ? undefined : JSON.stringify(body);
      const request = this.requestImpl({
        socketPath: this.socketPath, path, method, signal,
        headers: { Accept: "application/json", "X-Fusion-IDE-Control-Token": this.token, ...(encoded === undefined ? {} : { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(encoded) }) },
      }, (response) => {
        let size = 0;
        const chunks = [];
        response.on("data", (chunk) => {
          size += chunk.length;
          if (size > this.maxResponseBytes) { finish(new Error("Fusion IDE control response exceeds the limit")); request.destroy(); }
          else chunks.push(chunk);
        });
        response.once("error", finish);
        response.once("end", () => {
          if (response.statusCode < 200 || response.statusCode >= 300) return finish(new Error(`Fusion IDE control request failed with ${response.statusCode}`));
          try { finish(undefined, JSON.parse(Buffer.concat(chunks).toString("utf8") || "{}")); } catch { finish(new Error("Fusion IDE control returned invalid JSON")); }
        });
      });
      request.setTimeout(this.timeoutMs, () => { finish(new Error("Fusion IDE control request timed out")); request.destroy(); });
      request.once("error", finish);
      request.end(encoded);
    });
  }
}

module.exports = { ProjectIDEControlClient };
