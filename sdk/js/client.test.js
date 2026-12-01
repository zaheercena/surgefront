import assert from "node:assert/strict";
import http from "node:http";
import test from "node:test";

import { APIError, SurgeFront } from "./client.js";

test("rejects a base URL with userinfo", () => {
  assert.throws(() => new SurgeFront({ baseURL: "http://user:secret@127.0.0.1:9" }), /origin/);
});

test("health does not send the API key", async () => {
  const key = "sf_abcdef12_secret-value";
  const { baseURL, close, requests } = await listen((req, res) => {
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ status: "ok", version: "dev" }));
    requests.push(req);
  });
  try {
    const client = new SurgeFront({ baseURL, apiKey: key });
    const health = await client.health();
    assert.equal(health.status, "ok");
    assert.equal(health.version, "dev");
    assert.equal(requests[0].headers.authorization, undefined);
  } finally {
    await close();
  }
});

test("ready returns not_ready as APIError", async () => {
  const { baseURL, close } = await listen((_req, res) => {
    res.statusCode = 503;
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ status: "not_ready", checks: [{ name: "redis", status: "unavailable" }] }));
  });
  try {
    const client = new SurgeFront({ baseURL });
    await assert.rejects(client.ready(), (err) => {
      assert.ok(err instanceof APIError);
      assert.equal(err.status, 503);
      assert.equal(err.code, "not_ready");
      return true;
    });
  } finally {
    await close();
  }
});

test("join keeps a queued session and does not echo the key", async () => {
  const key = "sf_abcdef12_secret-value";
  let joinCount = 0;
  const { baseURL, close } = await listen((req, res) => {
    assert.equal(req.headers.authorization, `Bearer ${key}`);
    res.setHeader("content-type", "application/json");
    if (req.url === "/api/v1/queue/join") {
      joinCount += 1;
      if (joinCount > 1) {
        res.statusCode = 403;
        res.end(JSON.stringify({ error: { code: "rejected", message: "rejected" } }));
        return;
      }
      res.statusCode = 202;
      res.end(JSON.stringify({ decision: "queued", policy_id: "p1", session_id: "sess/1", position: 4 }));
      return;
    }
    if (req.url.startsWith("/api/v1/queue/status/")) {
      assert.equal(req.url, "/api/v1/queue/status/sess%2F1?policy_id=p1");
      res.end(JSON.stringify({ decision: "waiting", position: 3 }));
      return;
    }
    res.statusCode = 403;
    res.end(JSON.stringify({ error: { code: "rejected", message: "rejected" } }));
  });
  try {
    const client = new SurgeFront({ baseURL, apiKey: key });
    const joined = await client.join({ host: "shop.example.com", path: "/generate", method: "POST" });
    assert.equal(joined.httpStatus, 202);
    assert.equal(joined.decision, "queued");
    assert.equal(joined.position, 4);
    const status = await client.queueStatus("p1", "sess/1");
    assert.equal(status.position, 3);
    await assert.rejects(client.join({ host: "shop.example.com" }), (err) => {
      assert.ok(err instanceof APIError);
      assert.equal(err.code, "rejected");
      assert.equal(String(err).includes(key), false);
      return true;
    });
  } finally {
    await close();
  }
});

test("an authenticated call requires a key", async () => {
  const client = new SurgeFront({ baseURL: "http://127.0.0.1:9" });
  await assert.rejects(client.principal(), /api key is required/);
});

function listen(handler) {
  const requests = [];
  const server = http.createServer((req, res) => handler(req, res, requests));
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      resolve({
        baseURL: `http://127.0.0.1:${port}`,
        requests,
        close: () => new Promise((done, reject) => server.close((err) => (err ? reject(err) : done()))),
      });
    });
  });
}
