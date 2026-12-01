"use client";

import { Card, Table } from "@/components/ui";
import { api, type QueueRow } from "@/lib/api";
import { useLoad } from "@/lib/use-load";

export default function AnalyticsPage() {
  const { data, error } = useLoad(() => api<{ data: QueueRow[] }>("/api/v1/queues"));
  const rows = data?.data ?? [];
  const max = Math.max(1, ...rows.map((row) => row.waiting + row.admitted));

  return (
    <div className="grid gap-4">
      <header>
        <h1 className="text-2xl font-semibold">Analytics</h1>
        <p className="mt-1 text-sm text-zinc-600 dark:text-zinc-400">Each bar is the current waiting and admitted count for one queue policy. Request-rate history is in Prometheus, not in this table.</p>
      </header>
      {error ? <p role="alert">{error}</p> : null}
      <Card title="Live queues">
        <Table>
          <thead>
            <tr>
              <th>Policy</th>
              <th>Waiting</th>
              <th>Admitted</th>
              <th>Now</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.policy_id}>
                <td>{row.name}</td>
                <td className="tabular-nums">{row.configured ? row.waiting : "—"}</td>
                <td className="tabular-nums">{row.configured ? row.admitted : "—"}</td>
                <td>
                  {row.configured ? (
                    <span className="flex h-2 w-40 overflow-hidden rounded bg-zinc-200 dark:bg-zinc-800" aria-hidden="true">
                      <span className="bg-amber-700" style={{ width: `${(row.waiting / max) * 100}%` }} />
                      <span className="bg-zinc-700 dark:bg-zinc-300" style={{ width: `${(row.admitted / max) * 100}%` }} />
                    </span>
                  ) : (
                    "No Redis queue yet"
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
        {data && rows.length === 0 ? <p className="text-sm">No queue policies.</p> : null}
      </Card>
    </div>
  );
}
