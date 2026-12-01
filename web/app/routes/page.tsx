"use client";

import { useState } from "react";
import { Alert, Button, Field, Input, Select, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type Domain, type Page, type Policy, type Route } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

type Row = Route & { host: string; domain_id: string };

export default function RoutesPage() {
  const { data, error, reload } = useLoad(async () => {
    const [domains, policies] = await Promise.all([
      api<Page<Domain>>("/api/v1/domains?limit=100"),
      api<Page<Policy>>("/api/v1/policies?limit=100"),
    ]);
    const rows: Row[] = [];
    for (const domain of domains.data) {
      const routes = await api<{ data: Route[] }>(`/api/v1/domains/${domain.id}/routes`);
      for (const route of routes.data) rows.push({ ...route, host: domain.host, domain_id: domain.id });
    }
    return { domains: domains.data, policies: policies.data, rows };
  });
  const [domainID, setDomainID] = useState("");
  const [path, setPath] = useState("/");
  const [policyID, setPolicyID] = useState("");
  const [formError, setFormError] = useState("");

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    try {
      await api(`/api/v1/domains/${domainID}/routes`, {
        method: "POST",
        headers: { "Idempotency-Key": idempotencyKey() },
        body: JSON.stringify({ path, match: "prefix", policy_id: policyID }),
      });
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Protected routes</h1>
      <p className="text-sm text-zinc-600 dark:text-zinc-400">These routes belong to the PostgreSQL control plane. The YAML proxy does not read them.</p>
      {error ? <Alert>{error}</Alert> : null}
      <form onSubmit={create} className="grid gap-3 md:grid-cols-4 md:items-end">
        <Field label="Domain">
          <Select required value={domainID} onChange={(event) => setDomainID(event.target.value)}>
            <option value="">Select</option>
            {(data?.domains ?? []).map((item) => <option key={item.id} value={item.id}>{item.host}</option>)}
          </Select>
        </Field>
        <Field label="Path"><Input required value={path} onChange={(event) => setPath(event.target.value)} /></Field>
        <Field label="Policy">
          <Select required value={policyID} onChange={(event) => setPolicyID(event.target.value)}>
            <option value="">Select</option>
            {(data?.policies ?? []).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </Select>
        </Field>
        <Button type="submit">Add route</Button>
      </form>
      {formError ? <Alert>{formError}</Alert> : null}
      <Table>
        <thead><tr><th>Host</th><th>Path</th><th>Match</th><th>Methods</th></tr></thead>
        <tbody>
          {(data?.rows ?? []).map((row) => (
            <tr key={row.id}><td>{row.host}</td><td className="font-mono text-xs">{row.path}</td><td>{row.match}</td><td>{row.methods.length ? row.methods.join(", ") : "all"}</td></tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
