"use client";

import { Badge } from "@/components/ui";
import { api, readReady, type Health } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function HealthPage() {
  const { data, error } = useLoad(async () => {
    const [health, ready] = await Promise.all([api<Health>("/api/v1/health"), readReady()]);
    return { health, ready };
  });
  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">System health</h1>
      {error ? <p role="alert">{error}</p> : null}
      <p>Process <Badge tone={data?.health.status === "ok" ? "ok" : "warn"}>{data?.health.status ?? "…"}</Badge> <span className="font-mono text-xs">{data?.health.version}</span></p>
      <p>Readiness <Badge tone={data?.ready.status === "ready" ? "ok" : "warn"}>{data?.ready.status ?? "…"}</Badge></p>
      <ul className="grid gap-2">
        {(data?.ready.checks ?? []).map((check) => (
          <li key={check.name} className="flex items-center justify-between rounded-md border border-zinc-200 px-3 py-2 dark:border-zinc-800">
            <span>{check.name}</span>
            <Badge tone={check.status === "ok" ? "ok" : "warn"}>{check.status}</Badge>
          </li>
        ))}
      </ul>
    </div>
  );
}
