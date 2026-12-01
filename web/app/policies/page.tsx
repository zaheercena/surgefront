"use client";

import { useState } from "react";
import { Alert, Badge, Button, Field, Input, Select, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type Page, type Policy } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function PoliciesPage() {
  const { data, error, reload } = useLoad(() => api<Page<Policy>>("/api/v1/policies?limit=100"));
  const [name, setName] = useState("");
  const [action, setAction] = useState("bypass");
  const [formError, setFormError] = useState("");

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    const body: Record<string, unknown> = { name, action };
    if (action === "queue") {
      body.queue = {
        discipline: "fifo",
        capacity: 1000,
        admission_count: 10,
        admission_window: "1s",
        max_admitted: 100,
        session_ttl: "10m",
        admission_ttl: "2m",
        token_ttl: "2m",
        max_priority: 0,
        priority: 0,
        replay: "session",
        overflow: "reject",
        on_error: "closed",
      };
    }
    try {
      await api("/api/v1/policies", { method: "POST", headers: { "Idempotency-Key": idempotencyKey() }, body: JSON.stringify(body) });
      setName("");
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Policies</h1>
      {error ? <Alert>{error}</Alert> : null}
      <form onSubmit={create} className="grid gap-3 md:grid-cols-3 md:items-end">
        <Field label="Name"><Input required value={name} onChange={(event) => setName(event.target.value)} /></Field>
        <Field label="Action">
          <Select value={action} onChange={(event) => setAction(event.target.value)}>
            <option value="bypass">bypass</option>
            <option value="reject">reject</option>
            <option value="queue">queue</option>
          </Select>
        </Field>
        <Button type="submit">Add policy</Button>
      </form>
      {action === "queue" ? <p className="text-sm text-zinc-600 dark:text-zinc-400">A queue policy is created with a FIFO line of 1,000, admitting 10 per second, and fails closed.</p> : null}
      {formError ? <Alert>{formError}</Alert> : null}
      <Table>
        <thead><tr><th>Name</th><th>Action</th><th>Enabled</th></tr></thead>
        <tbody>
          {(data?.data ?? []).map((item) => (
            <tr key={item.id}><td>{item.name}</td><td><Badge tone={item.action === "reject" ? "warn" : "neutral"}>{item.action}</Badge></td><td>{item.enabled ? "yes" : "no"}</td></tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
