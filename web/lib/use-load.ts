"use client";

import { useEffect, useState } from "react";
import { ApiError } from "@/lib/api";

export function useLoad<T>(load: () => Promise<T>) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);

  useEffect(() => {
    let live = true;
    setError("");
    load()
      .then((value) => {
        if (live) setData(value);
      })
      .catch((err: unknown) => {
        if (live) setError(err instanceof ApiError ? err.message : "The request failed");
      });
    return () => {
      live = false;
    };
    // load is read once per tick. Callers pass a fresh function and use reload() to repeat.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tick]);

  return { data, error, reload: () => setTick((value) => value + 1) };
}
