# Protect one route

Start with one endpoint. Leave the rest of the application on its current path. SurgeFront does not replace a job scheduler or a worker fleet. For a batch or image-generation API, admit the request before it is enqueued in that system.

There are two independent doors.

## Browser traffic, YAML proxy

`examples/proxy/shop.yaml` bypasses the site and queues `/checkout`. The proxy reads that file. It does not read PostgreSQL policies, domains, or campaigns. Browsers that send `Accept: text/html` are redirected to the waiting room. Other clients receive 503 while they wait.

```bash
export SURGEFRONT_PROXY_CONFIG=$PWD/examples/proxy/shop.yaml
export SURGEFRONT_TOKEN_KEYS='kid:BASE64_32_BYTES'
surgefront serve
```

Replace `https://origin.example`, `shop.example.com`, and `trusted_proxies` before use. The sample parses as a production config with fail-open left off.

## Workers, admission API

A worker calls the control API with a key that has the `admission` scope. The Go client is `sdk/go`. The JavaScript client is `sdk/js`. Neither package is required for the proxy.

```bash
export SURGEFRONT_BASE_URL=http://127.0.0.1:8080
export SURGEFRONT_API_KEY='sf_...'
export SURGEFRONT_HOST=shop.example.com
export SURGEFRONT_PATH=/generate
go run ./examples/admission
```

`examples/admission/join.mjs` does the same call. Both print `queued` or `admitted`. They do not print the token. A queued worker polls `GET /api/v1/queue/status/{sessionID}` and only then submits the job to the existing scheduler. `single_use` tokens are consumed by `POST /api/v1/admission/validate`, not by join.

The database policy for that host and path is separate from `examples/proxy/shop.yaml`. Creating it in the API does not change the YAML proxy.
