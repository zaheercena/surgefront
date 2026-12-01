"use client";

import { useState } from "react";
import { Alert, Button, Field, Input, Select, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type Domain, type Page, type Policy, type Upstream } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function DomainsPage() {
  const { data, error, reload } = useLoad(async () => {
    const [domains, upstreams, policies] = await Promise.all([
      api<Page<Domain>>("/api/v1/domains?limit=100"),
      api<Page<Upstream>>("/api/v1/upstreams?limit=100"),
      api<Page<Policy>>("/api/v1/policies?limit=100"),
    ]);
    return { domains: domains.data, upstreams: upstreams.data, policies: policies.data };
  });
  const [host, setHost] = useState("");
  const [upstream, setUpstream] = useState("");
  const [policy, setPolicy] = useState("");
  const [formError, setFormError] = useState("");

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    try {
      await api("/api/v1/domains", {
        method: "POST",
        headers: { "Idempotency-Key": idempotencyKey() },
        body: JSON.stringify({ host, upstream_id: upstream, default_policy_id: policy || undefined }),
      });
      setHost("");
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Domains</h1>
      {error ? <Alert>{error}</Alert> : null}
      <form onSubmit={create} className="grid gap-3 md:grid-cols-4 md:items-end">
        <Field label="Host"><Input required value={host} onChange={(event) => setHost(event.target.value)} placeholder="shop.example.com" /></Field>
        <Field label="Upstream">
          <Select required value={upstream} onChange={(event) => setUpstream(event.target.value)}>
            <option value="">Select</option>
            {(data?.upstreams ?? []).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </Select>
        </Field>
        <Field label="Default policy">
          <Select value={policy} onChange={(event) => setPolicy(event.target.value)}>
            <option value="">None</option>
            {(data?.policies ?? []).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </Select>
        </Field>
        <Button type="submit">Add domain</Button>
      </form>
      {formError ? <Alert>{formError}</Alert> : null}
      <Table>
        <thead><tr><th>Host</th><th>Enabled</th></tr></thead>
        <tbody>
          {(data?.domains ?? []).map((item) => (
            <tr key={item.id}><td>{item.host}</td><td>{item.enabled ? "yes" : "no"}</td></tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
