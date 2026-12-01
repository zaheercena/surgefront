"use client";

import { useState } from "react";
import { Alert, Badge, Button, Field, Input, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type Campaign, type Page } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function CampaignsPage() {
  const { data, error, reload } = useLoad(() => api<Page<Campaign>>("/api/v1/campaigns?limit=100"));
  const [name, setName] = useState("");
  const [formError, setFormError] = useState("");

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    try {
      await api("/api/v1/campaigns", { method: "POST", headers: { "Idempotency-Key": idempotencyKey() }, body: JSON.stringify({ name }) });
      setName("");
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  async function setStatus(id: string, status: "activate" | "deactivate") {
    setFormError("");
    try {
      await api(`/api/v1/campaigns/${id}/${status}`, { method: "POST" });
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Update failed");
    }
  }

  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Campaigns</h1>
      {error ? <Alert>{error}</Alert> : null}
      {formError ? <Alert>{formError}</Alert> : null}
      <form onSubmit={create} className="flex flex-wrap items-end gap-3">
        <Field label="Name"><Input required value={name} onChange={(event) => setName(event.target.value)} /></Field>
        <Button type="submit">Add campaign</Button>
      </form>
      <Table>
        <thead><tr><th>Name</th><th>Status</th><th></th></tr></thead>
        <tbody>
          {(data?.data ?? []).map((item) => (
            <tr key={item.id}>
              <td>{item.name}</td>
              <td><Badge tone={item.status === "active" ? "ok" : "neutral"}>{item.status}</Badge></td>
              <td className="flex gap-2">
                {item.status !== "active" ? <Button type="button" size="sm" onClick={() => setStatus(item.id, "activate")}>Activate</Button> : null}
                {item.status === "active" ? <Button type="button" size="sm" variant="quiet" onClick={() => setStatus(item.id, "deactivate")}>Deactivate</Button> : null}
              </td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
