// Client for the SurgeFront control and admission API.
// The reverse proxy does not require this module. Browsers in the waiting room
// talk to the proxy. Use the client when a program joins a queue or calls the
// control API with an API key.

const maxBody = 1024 * 1024;

export class APIError extends Error {
  constructor(status, code, message) {
    super(code ? `surgefront api: status ${status} ${code}: ${message}` : `surgefront api: status ${status}`);
    this.name = "APIError";
    this.status = status;
    this.code = code;
    this.apiMessage = message;
  }
}

export class SurgeFront {
  constructor({ baseURL, apiKey = "", fetch: fetchImpl = globalThis.fetch } = {}) {
    const parsed = parseOrigin(baseURL);
    this.baseURL = parsed;
    this.apiKey = String(apiKey).trim();
    this.fetch = fetchImpl;
  }

  async health() {
    const response = await this.#send("GET", "/api/v1/health", { auth: false });
    return response.body;
  }

  async ready() {
    const response = await this.#send("GET", "/api/v1/ready", { auth: false, allowError: true });
    if (response.status === 503 && response.body && response.body.status) {
      const err = new APIError(503, response.body.status, "not ready");
      err.body = response.body;
      throw err;
    }
    if (response.status >= 400) {
      throw errorFrom(response.status, response.body);
    }
    return response.body;
  }

  principal() {
    return this.#json("GET", "/api/v1/principal");
  }

  async join(request) {
    const response = await this.#send("POST", "/api/v1/queue/join", { body: request, allowError: true });
    if (response.status === 200 || response.status === 202) {
      return { ...response.body, httpStatus: response.status };
    }
    throw errorFrom(response.status, response.body);
  }

  queueStatus(policyID, sessionID) {
    const path = `/api/v1/queue/status/${encodeURIComponent(sessionID)}?policy_id=${encodeURIComponent(policyID)}`;
    return this.#json("GET", path);
  }

  leave({ policyID, sessionID }) {
    return this.#json("POST", "/api/v1/queue/leave", { policy_id: policyID, session_id: sessionID });
  }

  validate(token) {
    return this.#json("POST", "/api/v1/admission/validate", { token });
  }

  request(method, path, body) {
    return this.#send(method, path, { body, allowError: false });
  }

  async #json(method, path, body) {
    const response = await this.#send(method, path, { body });
    return response.body;
  }

  async #send(method, path, { auth = true, body, allowError = false } = {}) {
    if (!path.startsWith("/")) {
      throw new Error("path must start with /");
    }
    const headers = { accept: "application/json" };
    let payload;
    if (body !== undefined && body !== null) {
      headers["content-type"] = "application/json";
      payload = JSON.stringify(body);
    }
    if (auth) {
      if (!this.apiKey) {
        throw new Error("api key is required");
      }
      headers.authorization = `Bearer ${this.apiKey}`;
    }
    const response = await this.fetch(this.baseURL + path, {
      method,
      headers,
      body: payload,
      redirect: "manual",
    });
    const text = await readLimited(response);
    const parsed = text ? JSON.parse(text) : null;
    if (!allowError && response.status >= 400) {
      throw errorFrom(response.status, parsed);
    }
    return { status: response.status, body: parsed };
  }
}

function parseOrigin(baseURL) {
  let parsed;
  try {
    parsed = new URL(baseURL);
  } catch {
    throw new Error("base URL must be an http or https origin without userinfo, query, or fragment");
  }
  if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || parsed.username || parsed.password || parsed.search || parsed.hash || parsed.pathname !== "/") {
    throw new Error("base URL must be an http or https origin without userinfo, query, or fragment");
  }
  return parsed.origin;
}

async function readLimited(response) {
  if (!response.body || typeof response.body.getReader !== "function") {
    const text = await response.text();
    if (text.length > maxBody) {
      throw new Error("response exceeds 1 MiB");
    }
    return text;
  }
  const reader = response.body.getReader();
  const chunks = [];
  let total = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      break;
    }
    total += value.byteLength;
    if (total > maxBody) {
      throw new Error("response exceeds 1 MiB");
    }
    chunks.push(value);
  }
  const merged = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    merged.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return new TextDecoder().decode(merged);
}

function errorFrom(status, body) {
  const code = body && body.error && body.error.code;
  const message = body && body.error && body.error.message;
  if (!code) {
    return new APIError(status, "http_error", "request failed");
  }
  return new APIError(status, code, message || "");
}
