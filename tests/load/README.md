# Load tests

These k6 scripts exercise a running SurgeFront. They do not start PostgreSQL, Redis, or the proxy. This repository does not publish a throughput number from them. A result is valid only with the hardware, the configuration, the duration, and the script that produced it.

SurgeFront is not a DDoS filter. Run these against a lab address.

```bash
k6 run tests/load/proxy.js
k6 run tests/load/queue.js
```

| Variable | Meaning |
| --- | --- |
| `SURGEFRONT_BASE_URL` | Process origin, default `http://127.0.0.1:8080` |
| `SURGEFRONT_TARGET_URL` | Proxied URL, default `http://127.0.0.1:8080/` |
| `SURGEFRONT_API_KEY` | Bearer key with `admission` for `queue.js` |
| `SURGEFRONT_HOST` | Host sent to `POST /api/v1/queue/join` |

`proxy.js` is a steady request rate with a short spike. `queue.js` joins one queue concurrently. Both fail the run when the error rate or the status checks fail. They do not print a capacity claim.
