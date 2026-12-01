"use client";

import { Table } from "@/components/ui";
import { api, type AuditEvent, type Page } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function AuditPage() {
  const { data, error } = useLoad(() => api<Page<AuditEvent>>("/api/v1/audit-logs?limit=100"));
  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Audit logs</h1>
      {error ? <p role="alert">{error}</p> : null}
      <Table>
        <thead><tr><th>When</th><th>Action</th><th>Resource</th></tr></thead>
        <tbody>
          {(data?.data ?? []).map((event) => (
            <tr key={event.id}>
              <td><time dateTime={event.created_at}>{event.created_at}</time></td>
              <td>{event.action}</td>
              <td>{event.resource_type}</td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
