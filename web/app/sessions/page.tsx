"use client";

import QueuesPage from "../queues/page";

export default function SessionsPage() {
  return (
    <div className="grid gap-4">
      <p className="text-sm text-zinc-600 dark:text-zinc-400">Session identifiers are bearer capabilities and are not listed. These counts are the waiting and admitted totals for each queue policy.</p>
      <QueuesPage />
    </div>
  );
}
