# Observability

Each SurgeFront process exposes its own series. Prometheus adds them across instances. There is no cluster-wide gauge inside the binary.

## Metrics

`GET /api/v1/metrics` is Prometheus text, version 0.0.4. Health and readiness stay separate. The metrics path is not an API-key route. Set `SURGEFRONT_METRICS_TOKEN` and send `Authorization: Bearer`. Production logs a warning when the token is empty. Keep the path off the public internet.

| Metric | Meaning |
| --- | --- |
| `surgefront_requests_total` | Requests by `result`: `admitted`, `queued`, `rejected`, `bypass`, `fail_open`, `error`, `unknown_host`, `no_route`, `room` |
| `surgefront_requests_admitted_total` | Admitted requests. `rate(surgefront_requests_admitted_total[5m])` is the admission rate |
| `surgefront_requests_queued_total` | Requests placed in a waiting room |
| `surgefront_requests_rejected_total` | Policy rejects, full queues, unknown hosts, and routes that do not match |
| `surgefront_queue_size` | Waiting sessions last reported for a queue id |
| `surgefront_active_sessions` | Admitted sessions last reported for a queue id |
| `surgefront_wait_duration_seconds` | Seconds from enqueue to the `Admit` grant on this process |
| `surgefront_proxy_request_duration_seconds` | Seconds inside the proxy handler |
| `surgefront_upstream_errors_total` | Origin requests the proxy failed to complete |
| `surgefront_redis_operations_total` | Queue scripts by `op` and `result` |
| `surgefront_admission_validation_total` | Token checks: `valid`, `invalid`, `replayed`, `revoked` |

Labels do not include session ids, hosts, tokens, or raw URLs. Queue gauges keep 256 ids. Further ids increment `surgefront_queue_series_dropped_total` and do not create a series. A join that admits inside the join script is not in the wait histogram. The histogram records grants made by `Admit`.

An example Grafana dashboard is `grafana-dashboard.json` in this directory. It includes admitted sessions, waiting sessions, admission rate, request results, and proxy latency. `deploy/observability` can load it into a local Grafana. `deploy/charts/observability` loads the same panels through Helm. See [the deployment example](../deployment/observability.md).

## Traces

Every response sets `traceparent`. A valid incoming `traceparent` keeps its trace id and becomes the parent span. Logs from `logging.New` include `trace_id` and `span_id` next to `request_id`.

`SURGEFRONT_OTLP_ENDPOINT` is an `http` or `https` origin. The process posts one server span per request to `{endpoint}/v1/traces` as OTLP/HTTP JSON. The span attributes are the method, the redacted route, and the status code. The export buffer holds 256 spans. A full buffer increments `surgefront_traces_dropped_total` and drops the span. The request does not wait for the collector.

## Logs

JSON is the default. Successful health, readiness, and metrics probes are debug. `/api/v1/queue/status/{id}` is logged as `/api/v1/queue/status/:id`. URL userinfo and common secret query parameters are redacted.

## Edge protection

SurgeFront is not a DDoS product. Put Cloudflare, AWS WAF, AWS Shield, or an equivalent filter in front of it. The proxy still enforces admission for the traffic that reaches it.
