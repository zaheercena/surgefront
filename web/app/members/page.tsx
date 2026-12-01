"use client";

import { useState } from "react";
import { Alert, Button, Field, Input, Select, Table } from "@/components/ui";
import { ApiError, api, idempotencyKey, type Member } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

const roles = ["owner", "administrator", "operator", "viewer"];

export default function MembersPage() {
  const { data, error, reload } = useLoad(() => api<{ data: Member[] }>("/api/v1/members"));
  const [email, setEmail] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [role, setRole] = useState("viewer");
  const [formError, setFormError] = useState("");

  async function create(event: React.FormEvent) {
    event.preventDefault();
    setFormError("");
    try {
      await api("/api/v1/members", {
        method: "POST",
        headers: { "Idempotency-Key": idempotencyKey() },
        body: JSON.stringify({ email, display_name: displayName, role }),
      });
      setEmail("");
      setDisplayName("");
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Create failed");
    }
  }

  async function changeRole(id: string, next: string) {
    try {
      await api(`/api/v1/members/${id}`, { method: "PUT", body: JSON.stringify({ role: next }) });
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Update failed");
    }
  }

  async function remove(id: string) {
    if (!window.confirm("Remove this member from the organization?")) return;
    try {
      await api(`/api/v1/members/${id}`, { method: "DELETE" });
      reload();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Remove failed");
    }
  }

  return (
    <div className="grid gap-4">
      <header>
        <h1 className="text-2xl font-semibold">Members</h1>
        <p className="mt-1 text-sm text-zinc-600 dark:text-zinc-400">Roles are stored on the membership. API access still depends on key scopes. No password is stored.</p>
      </header>
      {error ? <Alert>{error}</Alert> : null}
      {formError ? <Alert>{formError}</Alert> : null}
      <form onSubmit={create} className="grid gap-3 md:grid-cols-4 md:items-end">
        <Field label="Email"><Input required type="email" value={email} onChange={(event) => setEmail(event.target.value)} /></Field>
        <Field label="Display name"><Input required value={displayName} onChange={(event) => setDisplayName(event.target.value)} /></Field>
        <Field label="Role">
          <Select value={role} onChange={(event) => setRole(event.target.value)}>
            {roles.map((item) => <option key={item}>{item}</option>)}
          </Select>
        </Field>
        <Button type="submit">Add member</Button>
      </form>
      <Table>
        <thead><tr><th>Name</th><th>Email</th><th>Role</th><th></th></tr></thead>
        <tbody>
          {(data?.data ?? []).map((item) => (
            <tr key={item.id}>
              <td>{item.display_name}</td>
              <td>{item.email}</td>
              <td>
                <Select aria-label={`Role for ${item.display_name}`} value={item.role} onChange={(event) => changeRole(item.id, event.target.value)}>
                  {roles.map((roleName) => <option key={roleName}>{roleName}</option>)}
                </Select>
              </td>
              <td><Button type="button" size="sm" variant="quiet" onClick={() => remove(item.id)}>Remove</Button></td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
