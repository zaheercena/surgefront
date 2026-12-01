"use client";

import { useState } from "react";
import { Alert, Button, Field, Input, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type Page, type Upstream } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function UpstreamsPage() {
  const { data, error, reload } = useLoad(() => api<Page<Upstream>>("/api/v1/upstreams?limit=100"));
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [formError, setFormError] = useState("");

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    try {
      await api("/api/v1/upstreams", {
        method: "POST",
        headers: { "Idempotency-Key": idempotencyKey() },
        body: JSON.stringify({ name, url }),
      });
      setName("");
      setUrl("");
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Upstreams</h1>
      {error ? <Alert>{error}</Alert> : null}
      <form onSubmit={create} className="grid gap-3 rounded-lg border border-zinc-200 p-4 dark:border-zinc-800 md:grid-cols-[1fr_2fr_auto] md:items-end">
        <Field label="Name"><Input required value={name} onChange={(event) => setName(event.target.value)} /></Field>
        <Field label="URL"><Input required type="url" value={url} onChange={(event) => setUrl(event.target.value)} placeholder="https://origin.internal" /></Field>
        <Button type="submit">Add upstream</Button>
        {formError ? <Alert>{formError}</Alert> : null}
      </form>
      <Table>
        <thead><tr><th>Name</th><th>URL</th><th>Health</th></tr></thead>
        <tbody>
          {(data?.data ?? []).map((item) => (
            <tr key={item.id}><td>{item.name}</td><td className="font-mono text-xs">{item.url}</td><td>{item.health_path || "—"}</td></tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
