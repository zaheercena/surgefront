"use client";

import { api, type Health, type Principal } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function SettingsPage() {
  const { data, error } = useLoad(async () => {
    const [principal, health] = await Promise.all([api<Principal>("/api/v1/principal"), api<Health>("/api/v1/health")]);
    return { principal, health };
  });
  return (
    <div className="grid max-w-2xl gap-4">
      <h1 className="text-2xl font-semibold">Settings</h1>
      <p className="text-sm text-zinc-600 dark:text-zinc-400">Process settings are environment variables. This page does not write them.</p>
      {error ? <p role="alert">{error}</p> : null}
      <dl className="grid gap-3 text-sm">
        <div><dt className="text-zinc-500">Key</dt><dd>{data?.principal.name} · {data?.principal.prefix}</dd></div>
        <div><dt className="text-zinc-500">Organization</dt><dd className="font-mono text-xs">{data?.principal.organization_id}</dd></div>
        <div><dt className="text-zinc-500">Scopes</dt><dd>{data?.principal.scopes.join(", ")}</dd></div>
        <div><dt className="text-zinc-500">Version</dt><dd className="font-mono text-xs">{data?.health.version}</dd></div>
      </dl>
    </div>
  );
}
