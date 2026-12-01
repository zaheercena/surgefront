"use client";

import { Badge, Table } from "@/components/ui";
import { api, type QueueRow } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function QueuesPage() {
  const { data, error } = useLoad(() => api<{ data: QueueRow[] }>("/api/v1/queues"));
  return (
    <div className="grid gap-4">
      <h1 className="text-2xl font-semibold">Active queues</h1>
      {error ? <p role="alert">{error}</p> : null}
      <Table>
        <thead>
          <tr>
            <th>Name</th>
            <th>Waiting</th>
            <th>Admitted</th>
            <th>Redis</th>
          </tr>
        </thead>
        <tbody>
          {(data?.data ?? []).map((row) => (
            <tr key={row.policy_id}>
              <td>{row.name}</td>
              <td className="tabular-nums">{row.waiting}</td>
              <td className="tabular-nums">{row.admitted}</td>
              <td>{row.configured ? <Badge tone="ok">active</Badge> : <Badge>not started</Badge>}</td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
