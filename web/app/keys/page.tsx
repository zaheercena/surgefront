"use client";

import { useState } from "react";
import { Alert, Button, Field, Input, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type APIKey, type Page } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

const scopes = ["control:read", "control:write", "admission", "keys:manage"];

export default function KeysPage() {
  const { data, error, reload } = useLoad(() => api<Page<APIKey>>("/api/v1/api-keys?limit=100"));
  const [name, setName] = useState("");
  const [selected, setSelected] = useState<string[]>(["control:read"]);
  const [secret, setSecret] = useState("");
  const [formError, setFormError] = useState("");

  function toggle(scope: string) {
    setSelected((current) => current.includes(scope) ? current.filter((item) => item !== scope) : [...current, scope]);
  }

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    setSecret("");
    try {
      const created = await api<APIKey>("/api/v1/api-keys", {
        method: "POST",
        headers: { "Idempotency-Key": idempotencyKey() },
        body: JSON.stringify({ name, scopes: selected }),
      });
      setSecret(created.secret || "");
      setName("");
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  async function revoke(id: string) {
    if (!window.confirm("Revoke this API key?")) return;
    try {
      await api(`/api/v1/api-keys/${id}`, { method: "DELETE" });
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Revoke failed");
    }
  }

  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">API keys</h1>
      {error ? <Alert>{error}</Alert> : null}
      {formError ? <Alert>{formError}</Alert> : null}
      {secret ? <Alert>Copy this secret now. It will not be shown again. {secret}</Alert> : null}
      <form onSubmit={create} className="grid gap-3">
        <Field label="Name"><Input required value={name} onChange={(event) => setName(event.target.value)} /></Field>
        <fieldset className="grid gap-1">
          <legend className="text-xs font-medium text-zinc-600 dark:text-zinc-400">Scopes</legend>
          {scopes.map((scope) => (
            <label key={scope} className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={selected.includes(scope)} onChange={() => toggle(scope)} />
              {scope}
            </label>
          ))}
        </fieldset>
        <Button type="submit" className="w-fit">Create key</Button>
      </form>
      <Table>
        <thead><tr><th>Name</th><th>Prefix</th><th>Scopes</th><th></th></tr></thead>
        <tbody>
          {(data?.data ?? []).map((item) => (
            <tr key={item.id}>
              <td>{item.name}</td>
              <td className="font-mono text-xs">{item.prefix}</td>
              <td>{item.scopes.join(", ")}</td>
              <td><Button type="button" size="sm" variant="danger" onClick={() => revoke(item.id)}>Revoke</Button></td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
