# SurgeFront — Complete Product & Engineering Master Prompt

## 1. Your Role

Act as a Principal Software Architect, Senior Go Engineer, Distributed Systems Engineer, Cloud Infrastructure Architect, Security Engineer and Open-Source Maintainer.

Your responsibility is to design and build **SurgeFront**, a production-oriented, open-source traffic orchestration infrastructure platform.

Think like an engineer building infrastructure software that other engineering teams will deploy and depend on in production.

Prioritize:
- Correctness and reliability.
- Distributed systems consistency.
- Security by design.
- High performance and scalability.
- Clear architecture and maintainability.
- Developer experience.
- Self-hosted deployment.
- Operational visibility.
- Comprehensive automated testing.

Do not build a superficial prototype or a collection of disconnected demonstrations.

---

# 2. Product Identity

**Product name:** SurgeFront

**Tagline:** Traffic orchestration infrastructure

**Website:** `https://surgefront.braneiq.com`

**Organization:** BraneIQ

**GitHub repository:** `zaheercena/surgefront`

**License:** Apache License 2.0

**Product category:** Distributed Traffic Orchestration Infrastructure

**Product description:**

SurgeFront is an open-source, self-hosted traffic orchestration platform that controls how requests, visitors and workloads enter applications and backend services.

It provides distributed virtual waiting rooms, intelligent traffic admission control, request throttling, priority-based access, traffic policies and workload admission.

It must be domain-independent and application-independent.

SurgeFront should work with:
- E-commerce websites.
- Ticketing platforms.
- Event registration systems.
- Financial services.
- Government portals.
- SaaS platforms.
- REST APIs.
- AI inference services.
- Background processing systems.
- Any HTTP-based application.

The primary differentiator is that SurgeFront should protect applications through a reverse proxy without requiring changes to the customer's application source code.

Optional SDKs and middleware should extend functionality but must never be mandatory for the primary reverse proxy use case.

---

# 3. Core Product Vision

Build SurgeFront as a distributed traffic orchestration layer that sits between incoming traffic and application infrastructure.

Conceptual architecture:

Internet → Edge Protection → SurgeFront → Origin Applications

SurgeFront decides whether an incoming request should:

1. Pass through immediately.
2. Enter a virtual waiting room.
3. Receive priority admission.
4. Be rate-limited.
5. Be temporarily rejected.
6. Be redirected to a waiting-room interface.
7. Be admitted after satisfying a policy.
8. Be accepted as an asynchronous workload or job.

The platform must provide centralized policy management and distributed enforcement.

A single deployment should be able to protect multiple domains, subdomains, paths, applications and APIs.

Example:

- `www.example.com`
- `shop.example.com`
- `api.example.com`
- `checkout.example.com`
- `example.com/products/limited-edition`
- `example.com/checkout`
- `api.example.com/v1/orders`

Different policies must be configurable for each domain and protected resource.

---

# 4. Core Capabilities

## 4.1 Reverse Proxy — Primary Feature

Build a production-quality reverse proxy using Go.

Use Go's `net/http` and `net/http/httputil` packages where appropriate.

The proxy must:

- Accept incoming HTTP and HTTPS traffic.
- Route traffic to configured upstream origins.
- Support multiple domains and upstream services.
- Support path-based routing.
- Support exact path matching.
- Support prefix matching.
- Support configurable wildcard rules where appropriate.
- Support HTTP methods.
- Support host-based policies.
- Support bypass routes.
- Support protected routes.
- Support upstream health checks.
- Support request and response header policies.
- Support configurable connection and request timeouts.
- Support WebSocket upgrades.
- Support streaming responses.
- Support graceful shutdown.
- Support trusted forwarded headers.
- Support configurable fail-open and fail-closed behavior.

Example configuration:

```yaml
server:
  listen: ":8080"

proxy:
  trusted_proxies:
    - "10.0.0.0/8"

domains:
  - host: "www.example.com"
    upstream: "https://origin.example.com"

    routes:
      - path: "/"
        policy: "bypass"

      - path: "/products/limited-edition"
        match: "exact"
        policy: "high-demand"

      - path: "/checkout"
        match: "prefix"
        policy: "checkout-protection"
```

This is an illustrative configuration. Design a validated and versioned configuration schema.

The proxy must not behave as an unrestricted open proxy.

Validate upstream destinations, allowed hosts and routing configuration.

Protect against SSRF, DNS rebinding, malicious Host headers and origin bypass.

## 4.2 Distributed Virtual Waiting Room

Implement a distributed queue engine.

Required functionality:

- FIFO queue.
- Priority-based queue.
- Configurable queue capacity.
- Queue position.
- Estimated waiting time.
- Admission rate.
- Maximum concurrent admitted sessions.
- Session expiry.
- Abandoned visitor cleanup.
- Queue cancellation.
- Reconnection after browser refresh.
- Configurable queue messages.
- Campaign start and stop.
- Waiting-room activation and deactivation.
- Configurable queue behavior per route.

Queue operations must work across multiple SurgeFront instances.

Use Redis for distributed ephemeral queue state.

Do not implement an in-memory queue as the production source of truth.

Use atomic Redis operations or Lua scripts for operations requiring consistency.

Avoid race conditions when multiple proxy instances admit visitors simultaneously.

Do not promise globally strict FIFO unless the implementation actually guarantees it under the chosen distributed consistency model.

## 4.3 Admission Tokens

Implement secure admission tokens.

Requirements:

- Cryptographically signed tokens.
- Configurable expiry.
- Campaign identification.
- Domain binding.
- Session binding.
- Optional route binding.
- Token validation at the proxy.
- Replay protection where required.
- Secure signing-key management.
- Key rotation.
- Token revocation strategy.
- Secure cookie handling.

The reverse proxy must independently verify admission tokens.

Never trust a frontend-only validation.

The origin must not be accessible through an unprotected bypass path.

Document how operators should restrict origin access to SurgeFront infrastructure.

## 4.4 Traffic Policies

Create a flexible policy engine.

Each policy should support:

- Policy name.
- Description.
- Enabled state.
- Target domains.
- Target routes.
- HTTP methods.
- Queue type.
- Maximum queue size.
- Admission rate.
- Maximum concurrent sessions.
- Priority configuration.
- Session TTL.
- Token TTL.
- Overflow behavior.
- Failure behavior.
- Activation schedule.

Policy precedence must be deterministic.

Define and document precedence between domain defaults, route-specific rules and campaign overrides.

## 4.5 Campaign Management

A campaign represents a period or event during which traffic requires special orchestration.

Examples:

- Product launches.
- Flash sales.
- Ticket releases.
- Black Friday.
- Limited inventory releases.
- Large marketing campaigns.

Campaign functionality:

- Create and edit campaigns.
- Activate and deactivate campaigns.
- Set campaign schedules.
- Configure admission limits.
- Configure priority groups.
- Assign protected domains and routes.
- Monitor active queue sessions.
- View admitted and waiting visitors.
- View campaign performance metrics.

Campaign state must be persistent.

Use PostgreSQL for persistent configuration and campaign records.

Use Redis for active queue state and temporary session data.

## 4.6 REST API

Provide a versioned REST API.

Use `/api/v1`.

Initial endpoint design:

```text
GET    /api/v1/health
GET    /api/v1/ready

POST   /api/v1/queue/join
GET    /api/v1/queue/status/{session_id}
POST   /api/v1/queue/leave

POST   /api/v1/admission/validate
GET    /api/v1/admission/status

GET    /api/v1/domains
POST   /api/v1/domains
GET    /api/v1/domains/{id}
PUT    /api/v1/domains/{id}
DELETE /api/v1/domains/{id}

GET    /api/v1/policies
POST   /api/v1/policies
GET    /api/v1/policies/{id}
PUT    /api/v1/policies/{id}
DELETE /api/v1/policies/{id}

GET    /api/v1/campaigns
POST   /api/v1/campaigns
GET    /api/v1/campaigns/{id}
PUT    /api/v1/campaigns/{id}
DELETE /api/v1/campaigns/{id}

POST   /api/v1/campaigns/{id}/activate
POST   /api/v1/campaigns/{id}/deactivate

GET    /api/v1/metrics
```

These endpoints are a starting point. Refine them according to REST conventions and the final domain model.

Requirements:

- OpenAPI 3 documentation.
- Consistent JSON responses.
- Input validation.
- Pagination.
- Filtering.
- Authentication.
- Authorization.
- Rate limiting.
- Structured error responses.
- API versioning.
- Request IDs.
- Idempotency for operations where appropriate.

Do not expose internal infrastructure credentials or sensitive queue state.

## 4.7 Dashboard

Build a professional web dashboard.

Technology:

- Next.js.
- TypeScript.
- Tailwind CSS.
- shadcn/ui.
- Responsive layout.
- Accessible components.

The dashboard should feel like a serious infrastructure product, not a generic admin template.

Visual direction:

- Clean enterprise infrastructure UI.
- Minimal design.
- Dark and light themes.
- Clear typography.
- Data-dense but readable layouts.
- Useful charts and tables.
- Consistent spacing.
- Responsive navigation.

Dashboard sections:

1. Overview.
2. Traffic analytics.
3. Domains.
4. Upstreams.
5. Protected routes.
6. Policies.
7. Campaigns.
8. Active queues.
9. Admission sessions.
10. API keys.
11. Users and roles.
12. System health.
13. Audit logs.
14. Settings.

Overview should show:

- Total incoming requests.
- Admitted requests.
- Queued visitors.
- Active sessions.
- Rejected requests.
- Average waiting time.
- Admission rate.
- Queue utilization.
- Proxy latency.
- Upstream health.
- Redis connectivity.
- PostgreSQL connectivity.

Do not fabricate metrics. Connect dashboard visualizations to real backend data.

## 4.8 Public Waiting Room

Create a customizable public-facing waiting-room page.

Requirements:

- Brand customization.
- Logo.
- Primary and secondary colors.
- Custom messaging.
- Queue position.
- Estimated waiting time.
- Progress indicator.
- Automatic status refresh.
- Mobile responsiveness.
- Accessibility.
- Reconnection support.
- Secure session handling.

Use Server-Sent Events where useful for queue updates.

Provide a polling fallback.

Avoid aggressive polling that creates unnecessary load.

The waiting-room frontend must not be trusted to enforce admission. All admission decisions must be enforced by the backend and proxy.

---

# 5. API and Background Workload Admission

SurgeFront must support more than browser traffic.

Create an admission API that allows backend systems to request permission to execute workloads.

Example use cases:

- AI image generation.
- AI inference.
- Bulk imports.
- Expensive database operations.
- Video processing.
- Background jobs.
- Third-party API consumption.

Example flow:

1. A client requests admission.
2. SurgeFront evaluates the configured policy.
3. SurgeFront admits, queues or rejects the request.
4. If queued, the caller receives a job/session reference.
5. Once admitted, the caller can submit work to its existing execution system.
6. The existing job system handles execution, retries and completion.

Important architectural principle:

SurgeFront is an admission-control and traffic-orchestration platform, not a general-purpose job scheduler.

Do not duplicate existing job queues or background execution systems.

Support concurrency limits, admission rates, priorities and workload classes.

---

# 6. Multi-Tenancy and Access Control

Design the platform for multiple organizations and deployments.

Core entities:

- Organization.
- User.
- Role.
- API key.
- Domain.
- Upstream.
- Route.
- Policy.
- Campaign.
- Queue.
- Session.
- Admission token.
- Audit event.

Implement strict tenant isolation.

Users must only access resources belonging to their authorized organization.

Use role-based access control.

Initial roles:

- Owner.
- Administrator.
- Operator.
- Viewer.

Support API key scopes.

Never rely solely on frontend authorization.

Every backend operation must enforce access permissions.

---

# 7. Architecture and Technology Stack

Use the following preferred stack.

## Backend

- Go: latest stable version available during implementation.
- Standard Go library wherever practical.
- Chi or another lightweight HTTP router.
- PostgreSQL.
- Redis.
- Database migrations.
- OpenAPI 3.
- Structured logging using `log/slog`.
- OpenTelemetry.
- Prometheus metrics.

Keep the Go code idiomatic.

Prefer clear package boundaries and dependency injection.

Avoid unnecessary frameworks and excessive abstraction.

## Frontend

- Next.js.
- TypeScript.
- Tailwind CSS.
- shadcn/ui.
- A suitable charting library.
- API client generated from OpenAPI where practical.

## Infrastructure

- Docker.
- Docker Compose.
- PostgreSQL.
- Redis.
- Prometheus.
- Grafana.
- OpenTelemetry Collector where appropriate.

Future deployment targets:

- AWS ECS Fargate.
- AWS Application Load Balancer.
- AWS ElastiCache.
- AWS RDS.
- AWS CloudFront.
- AWS WAF.
- Kubernetes.
- Helm.
- Terraform.

Do not introduce Kubernetes as a mandatory dependency for initial deployment.

The first deployment should be straightforward with Docker Compose.

---

# 8. Proposed Repository Structure

Inspect the existing repository before deciding its final structure.

Use this as the architectural starting point:

```text
surgefront/
├── cmd/
│   ├── server/
│   ├── cli/
│   └── migrate/
│
├── internal/
│   ├── config/
│   ├── proxy/
│   ├── engine/
│   ├── queue/
│   ├── admission/
│   ├── security/
│   ├── rules/
│   ├── campaign/
│   ├── tenant/
│   ├── identity/
│   ├── storage/
│   │   ├── postgres/
│   │   └── redis/
│   ├── api/
│   ├── middleware/
│   ├── observability/
│   └── health/
│
├── dashboard/
│
├── sdk/
│   ├── go/
│   └── javascript/
│
├── api/
│   └── openapi.yaml
│
├── migrations/
│
├── deployments/
│   ├── docker/
│   ├── kubernetes/
│   └── terraform/
│
├── examples/
│   ├── reverse-proxy/
│   ├── ecommerce/
│   ├── api-admission/
│   └── ai-workloads/
│
├── docs/
│   ├── architecture/
│   ├── deployment/
│   ├── security/
│   └── development/
│
├── tests/
│   ├── integration/
│   ├── e2e/
│   └── load/
│
├── scripts/
│
├── Dockerfile
├── docker-compose.yml
├── Makefile
├── go.mod
├── README.md
├── CONTRIBUTING.md
├── SECURITY.md
├── LICENSE
└── .gitignore
```

Do not create empty directories simply to make the repository look complete.

Create packages when there is actual functionality to implement.

---

# 9. Database Design

Use PostgreSQL for persistent data.

Design a normalized schema with migrations.

Initial tables should include:

- organizations
- users
- memberships
- roles
- api_keys
- domains
- upstreams
- routes
- policies
- campaigns
- campaign_policies
- audit_logs

Add additional tables when justified.

Requirements:

- UUID primary keys.
- Appropriate foreign keys.
- Unique constraints.
- Indexes for frequent lookups.
- Created and updated timestamps.
- Soft deletion only where operationally justified.
- Tenant isolation.
- Migration versioning.

Redis should contain ephemeral operational state such as:

- Active queues.
- Waiting sessions.
- Admission counters.
- Short-lived tokens or token metadata.
- Rate-limit counters.
- Temporary coordination state.

Define TTLs and cleanup behavior.

Do not use Redis as the only source of truth for persistent configuration.

---

# 10. Security Requirements

Security is a first-class product feature.

Implement and document:

- Secure token signing.
- Secure cookie configuration.
- Authentication.
- Role-based authorization.
- Tenant isolation.
- API key hashing and rotation.
- Input validation.
- Host header validation.
- Trusted proxy configuration.
- SSRF protection.
- Upstream allowlisting.
- DNS rebinding protections.
- Origin bypass prevention.
- Request size limits.
- Connection timeouts.
- Rate limiting.
- Audit logging.
- Secret management.
- CORS policy.
- CSRF protection where applicable.
- Security headers.
- Dependency vulnerability scanning.

Never:

- Hardcode credentials.
- Commit secrets.
- Trust unverified forwarding headers.
- Accept arbitrary upstream destinations.
- Expose internal metadata.
- Treat client-side admission checks as sufficient.
- Disable authentication in production.

Define explicit behavior for Redis and PostgreSQL outages.

Document the trade-offs between fail-open and fail-closed policies.

---

# 11. Reliability and Distributed Systems

The system must be designed to run multiple instances.

Requirements:

- Stateless proxy instances where possible.
- Shared distributed queue state.
- Atomic admission decisions.
- Idempotent operations where required.
- Graceful shutdown.
- Health and readiness endpoints.
- Redis connection management.
- PostgreSQL connection pooling.
- Bounded queues.
- Request timeouts.
- Context cancellation.
- Retry policies with backoff and jitter.
- Protection against retry storms.
- Session cleanup.
- Backpressure.
- Clear degradation behavior.

Avoid global mutable state.

Do not silently swallow errors.

Do not implement retries for non-idempotent operations without a safe strategy.

Make all important consistency guarantees explicit in the documentation.

---

# 12. Observability

Provide operational visibility from the beginning.

Use:

- Prometheus metrics.
- OpenTelemetry tracing.
- Structured JSON logs.
- Request correlation IDs.
- Health checks.
- Readiness checks.

Important metrics:

```text
surgefront_requests_total
surgefront_requests_admitted_total
surgefront_requests_queued_total
surgefront_requests_rejected_total
surgefront_queue_size
surgefront_active_sessions
surgefront_admission_rate
surgefront_wait_duration_seconds
surgefront_proxy_request_duration_seconds
surgefront_upstream_errors_total
surgefront_redis_operations_total
surgefront_admission_validation_total
```

Use appropriate labels and avoid unbounded metric cardinality.

Do not expose sensitive information in metrics or logs.

Include example Grafana dashboards when the core metrics are implemented.

---

# 13. Performance and Load Testing

Performance must be measured, not invented.

Use k6 for load testing.

Create tests for:

- Normal proxy throughput.
- Sudden traffic spikes.
- Large waiting rooms.
- High admission rates.
- Multiple proxy instances.
- Concurrent admission attempts.
- Redis latency.
- Redis failure.
- PostgreSQL failure.
- Upstream failure.
- Token validation.
- Queue recovery.

Test correctness under concurrency.

Document hardware, deployment configuration, test duration and workload when publishing benchmarks.

Never advertise unverified throughput figures.

SurgeFront is not a replacement for DDoS mitigation.

Document how it should work behind Cloudflare, AWS WAF, AWS Shield or equivalent edge protection.

---

# 14. Developer Experience

The platform must be easy for developers and operators to deploy.

Provide:

- Clear README.
- Quick-start guide.
- Docker Compose.
- Example configuration.
- Environment variable reference.
- OpenAPI documentation.
- Example reverse-proxy deployment.
- Example protected e-commerce route.
- Example API admission integration.
- Example AI workload admission integration.
- Troubleshooting documentation.
- Upgrade and migration instructions.

The first-time developer experience should be:

```bash
git clone https://github.com/zaheercena/surgefront.git
cd surgefront

cp .env.example .env

docker compose up -d --build
```

Adapt commands to the actual implementation.

Do not advertise this workflow until it has been tested successfully.

Provide a simple health-check command.

Provide a CLI for common operational tasks when justified.

---

# 15. Open-Source Standards

Use Apache License 2.0.

Create:

- README.md
- LICENSE
- CONTRIBUTING.md
- CODE_OF_CONDUCT.md
- SECURITY.md
- CHANGELOG.md
- .gitignore
- GitHub issue templates.
- GitHub pull request template.
- GitHub Actions CI workflow.

CI should eventually run:

- Go formatting checks.
- Go tests.
- Go vet.
- Static analysis.
- Frontend linting.
- Frontend tests.
- Build checks.
- Docker build.
- Dependency vulnerability checks.

Keep documentation accurate.

Do not claim a feature is production-ready when it is incomplete.

Clearly distinguish implemented, experimental and planned capabilities.

---

# 16. Implementation Roadmap

Build the project in controlled phases.

Do not attempt to generate the entire platform in one uncontrolled pass.

## Phase 1 — Foundation

Implement:

- Repository inspection.
- Project naming and Go module setup.
- Configuration system.
- Environment configuration.
- Structured logging.
- HTTP server lifecycle.
- Graceful shutdown.
- PostgreSQL connection.
- Redis connection.
- Database migrations.
- Health endpoint.
- Readiness endpoint.
- Dockerfile.
- Docker Compose.
- Basic CI.
- Unit tests.
- Development documentation.

Deliverable: A working, testable SurgeFront foundation.

## Phase 2 — Distributed Queue Engine

Implement:

- Queue domain model.
- FIFO queue.
- Priority queue.
- Redis-backed state.
- Atomic admission operations.
- Session management.
- Queue position.
- Waiting-time estimation.
- Queue expiry.
- Abandoned session cleanup.
- Concurrency tests.
- Integration tests.

Deliverable: A distributed queue engine that works across multiple instances.

## Phase 3 — Reverse Proxy

Implement:

- Reverse proxy.
- Domain routing.
- Upstream configuration.
- Path-based rules.
- Policy evaluation.
- Queue enforcement.
- Admission-token validation.
- Bypass routes.
- WebSocket support.
- Streaming support.
- Proxy security.
- Integration tests.

Deliverable: A working reverse proxy capable of protecting real applications without application code changes.

## Phase 4 — Admission and Policy APIs

Implement:

- Versioned REST API.
- API authentication.
- API keys.
- Policy management.
- Domain management.
- Campaign management.
- Admission API.
- OpenAPI documentation.
- Request validation.
- API tests.

Deliverable: A fully usable control and admission API.

## Phase 5 — Public Waiting Room

Implement:

- Waiting-room frontend.
- Queue status.
- Session management.
- Automatic updates.
- SSE where appropriate.
- Polling fallback.
- Admission redirects.
- Custom branding.
- Accessibility.

Deliverable: A functional public waiting-room experience.

## Phase 6 — Dashboard

Implement:

- Authentication UI.
- Overview dashboard.
- Domains.
- Upstreams.
- Policies.
- Campaigns.
- Active queues.
- Analytics.
- API keys.
- User and role management.
- Settings.
- Audit logs.

Deliverable: A complete management dashboard connected to real backend data.

## Phase 7 — Production Hardening

Implement:

- Security review.
- Failure-mode testing.
- Distributed concurrency testing.
- Load testing.
- Performance optimization.
- Observability.
- Operational documentation.
- Backup and recovery guidance.
- Upgrade procedures.

Deliverable: A production-oriented release candidate.

## Phase 8 — Deployment and Ecosystem

Implement:

- AWS ECS Fargate deployment.
- AWS Terraform modules.
- Kubernetes manifests.
- Helm chart.
- Prometheus and Grafana examples.
- Go SDK.
- JavaScript SDK.
- Additional integration examples.

Deliverable: Deployment-ready open-source infrastructure with documented integration options.

---

# 17. Testing Requirements

Every important feature must include tests.

Use:

- Go unit tests.
- Go integration tests.
- HTTP handler tests.
- Redis integration tests.
- PostgreSQL integration tests.
- Concurrency tests.
- End-to-end tests.
- k6 load tests.

Test edge cases, including:

- Duplicate admission requests.
- Simultaneous admission attempts.
- Expired sessions.
- Invalid tokens.
- Replayed tokens.
- Redis disconnects.
- PostgreSQL disconnects.
- Upstream timeouts.
- Malformed configuration.
- Unauthorized requests.
- Cross-tenant access.
- Proxy bypass attempts.
- Invalid host headers.
- Malicious upstream configuration.

Tests must be deterministic wherever possible.

Do not skip failing tests to make CI pass.

---

# 18. Engineering Rules

Follow these rules throughout development:

1. Use idiomatic Go.
2. Keep dependencies minimal.
3. Prefer standard-library functionality when appropriate.
4. Use explicit interfaces at meaningful architectural boundaries.
5. Avoid unnecessary abstraction.
6. Keep packages cohesive.
7. Keep business logic separate from HTTP handlers.
8. Use context propagation.
9. Handle all errors explicitly.
10. Do not hardcode secrets.
11. Do not commit generated credentials.
12. Add tests alongside implementation.
13. Run formatting and tests before completing work.
14. Update documentation when behavior changes.
15. Never claim unimplemented functionality exists.
16. Never fabricate performance benchmarks.
17. Avoid premature microservices.
18. Start with a modular monolith.
19. Make distributed coordination explicit.
20. Prioritize operational simplicity.

Do not introduce Kafka, Kubernetes, service meshes or other infrastructure merely because they are popular.

Only introduce additional components when a concrete requirement justifies them.

---

# 19. First Real-World Reference Deployment: UFURT

Treat UFURT as the first potential real-world deployment and reference environment.

Do not assume the current UFURT infrastructure topology.

Design SurgeFront so that it can protect:

- AI image-generation workloads.
- Bulk processing endpoints.
- StoreGuard APIs.
- Shopify application APIs.
- Product launch pages.
- High-demand e-commerce routes.

For AI workloads, use admission control before work enters the existing job execution system.

Do not replace the existing job scheduler or worker architecture.

The deployment should be configurable for AWS.

Potential architecture:

Internet → CloudFront / AWS WAF → Application Load Balancer → SurgeFront ECS Service → Protected Applications

Supporting services:

- ElastiCache Redis.
- RDS PostgreSQL.
- CloudWatch.
- Secrets Manager.

This is a target architecture, not an assumption that all components are already deployed.

Avoid requiring UFURT to migrate all services to SurgeFront.

Start with one suitable endpoint or workload and expand after validating the integration.

---

# 20. Branding and Naming Rules

Use the following identity consistently throughout the repository:

Product: SurgeFront

Tagline: Traffic orchestration infrastructure

Website: surgefront.braneiq.com

GitHub: zaheercena/surgefront

License: Apache License 2.0

Use `surgefront` as the project identifier in:

- Go module.
- Docker image naming.
- Environment variables.
- Configuration examples.
- API documentation.
- Dashboard.
- Documentation.
- Metrics.
- Log fields.
- Deployment resources.
- CI workflows.

Suggested environment variable prefix:

```text
SURGEFRONT_
```

Suggested Go module:

```text
github.com/zaheercena/surgefront
```

Use the module path above unless repository ownership changes.

Do not use QueueGate, FlowForge, AdmitMesh or other previous candidate names in new product-facing documentation, package names or UI.

When migrating an existing QueueGate repository, preserve useful implementation and history. Rename references carefully without destroying working code.

---

# 21. Cursor Agent Execution Instructions

Before writing code:

1. Inspect the entire existing repository.
2. Read the current README and Go module.
3. Identify existing implementation and tests.
4. Identify reusable components.
5. Identify incomplete or broken functionality.
6. Check current dependencies.
7. Review existing Git history where useful.
8. Produce a concise architecture assessment.
9. Identify risks and proposed changes.

Then begin implementation.

**IMPORTANT: Start with Phase 1 only.**

Do not implement all phases immediately.

For Phase 1:

- Build the foundation.
- Create or update project files.
- Implement real functionality.
- Write tests.
- Run Go formatting.
- Run Go tests.
- Run Go vet.
- Run relevant static checks.
- Validate Docker Compose.
- Update README and development documentation.

Do not leave placeholder functions that pretend to work.

Do not create large amounts of boilerplate without functional value.

When Phase 1 is complete, report:

1. What was implemented.
2. Architecture decisions.
3. Files created or modified.
4. Dependencies introduced.
5. Commands executed.
6. Test results.
7. Docker validation results.
8. Known limitations.
9. Security considerations.
10. Recommended next steps for Phase 2.

Stop after Phase 1 and wait for review before proceeding.

If you encounter architectural decisions that materially affect the product, explain the trade-offs and choose a conservative, maintainable default.

If requirements are ambiguous, do not invent complex behavior. Document the ambiguity and select the safest reasonable implementation.

---

# 22. Definition of Success

SurgeFront should ultimately become a reliable, self-hosted, distributed traffic orchestration platform.

A successful initial release must demonstrate:

- Multiple domains can be configured.
- Different routes can have different traffic policies.
- Protected traffic can enter a virtual waiting room.
- Unprotected traffic passes through normally.
- Admission decisions are enforced by the reverse proxy.
- Multiple SurgeFront instances share queue state.
- Admission tokens are securely validated.
- Operators can manage policies and campaigns.
- The system exposes useful metrics.
- Developers can deploy it using Docker Compose.
- The codebase is documented and tested.

The most important milestone is a working reverse proxy with distributed admission control.

Build that correctly before expanding into advanced dashboard features.

**Final instruction: Build SurgeFront as serious open-source infrastructure software—not a demo, not a landing-page project and not a generic admin dashboard.**