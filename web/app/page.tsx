"use client";

import { Card } from "@/components/ui";
import { api, readReady, type AuditEvent, type Page, type Principal, type QueueRow, type Ready } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

type Counts = {
  principal: Principal;
  upstreams: number;
  upstreamsMore: boolean;
  domains: number;
  domainsMore: boolean;
  policies: number;
  policiesMore: boolean;
  campaigns: number;
  campaignsMore: boolean;
  queues: QueueRow[];
  ready: Ready;
  audit: AuditEvent[];
};

const prometheus = [
  "surgefront_requests_total",
  "surgefront_requests_admitted_total",
  "surgefront_requests_rejected_total",
  "surgefront_wait_duration_seconds",
  "rate(surgefront_requests_admitted_total[5m])",
  "surgefront_proxy_request_duration_seconds",
];

export default function OverviewPage() {
  const { data, error } = useLoad<Counts>(async () => {
    const [principal, upstreams, domains, policies, campaigns, queues, ready, audit] = await Promise.all([
      api<Principal>("/api/v1/principal"),
      api<Page<{ id: string }>>("/api/v1/upstreams?limit=100"),
      api<Page<{ id: string }>>("/api/v1/domains?limit=100"),
      api<Page<{ id: string }>>("/api/v1/policies?limit=100"),
      api<Page<{ id: string }>>("/api/v1/campaigns?limit=100"),
      api<{ data: QueueRow[] }>("/api/v1/queues"),
      readReady(),
      api<Page<AuditEvent>>("/api/v1/audit-logs?limit=8"),
    ]);
    return {
      principal,
      upstreams: upstreams.data.length,
      upstreamsMore: Boolean(upstreams.next_cursor),
      domains: domains.data.length,
      domainsMore: Boolean(domains.next_cursor),
      policies: policies.data.length,
      policiesMore: Boolean(policies.next_cursor),
      campaigns: campaigns.data.length,
      campaignsMore: Boolean(campaigns.next_cursor),
      queues: queues.data,
      ready,
      audit: audit.data,
    };
  });

  const waiting = data?.queues.reduce((sum, row) => sum + row.waiting, 0) ?? 0;
  const admitted = data?.queues.reduce((sum, row) => sum + row.admitted, 0) ?? 0;

  return (
    <div className="grid gap-4">
      <header>
        <h1 className="text-2xl font-semibold">Overview</h1>
        <p className="mt-1 text-sm text-zinc-600 dark:text-zinc-400">Counts come from the control plane and from live Redis queues. Request and latency series are Prometheus metrics, not charts on this page.</p>
      </header>
      {error ? <p role="alert">{error}</p> : null}
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Metric label="Upstreams" value={data ? count(data.upstreams, data.upstreamsMore) : "…"} />
        <Metric label="Domains" value={data ? count(data.domains, data.domainsMore) : "…"} />
        <Metric label="Policies" value={data ? count(data.policies, data.policiesMore) : "…"} />
        <Metric label="Campaigns" value={data ? count(data.campaigns, data.campaignsMore) : "…"} />
        <Metric label="Waiting now" value={data ? String(waiting) : "…"} />
        <Metric label="Admitted now" value={data ? String(admitted) : "…"} />
        <Metric label="PostgreSQL" value={check(data?.ready, "postgres")} />
        <Metric label="Redis" value={check(data?.ready, "redis")} />
      </div>
      <Card title="Prometheus">
        <ul className="grid gap-1 text-sm text-zinc-600 dark:text-zinc-400">
          {prometheus.map((item) => (
            <li key={item} className="font-mono text-xs">{item}</li>
          ))}
        </ul>
      </Card>
      <Card title="Recent audit">
        <ul className="grid gap-2 text-sm">
          {(data?.audit ?? []).map((event) => (
            <li key={event.id} className="flex justify-between gap-4">
              <span>{event.action}</span>
              <time dateTime={event.created_at}>{event.created_at}</time>
            </li>
          ))}
          {data && data.audit.length === 0 ? <li>No audit events yet.</li> : null}
        </ul>
      </Card>
    </div>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-zinc-900">
      <p className="text-xs uppercase tracking-wide text-zinc-500">{label}</p>
      <p className="mt-2 text-2xl font-semibold tabular-nums">{value}</p>
    </div>
  );
}

function count(value: number, more: boolean) {
  return more ? `${value}+` : String(value);
}

function check(ready: Ready | undefined, name: string) {
  if (!ready) return "…";
  return ready.checks.find((item) => item.name === name)?.status ?? "unavailable";
}
