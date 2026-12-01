"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { Alert, Button, Field, Input } from "@/components/ui";
import { ApiError, api, clearKey, saveKey, type Principal } from "@/lib/api";

export default function SignInPage() {
  const router = useRouter();
  const [secret, setSecret] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError("");
    setPending(true);
    saveKey(secret);
    try {
      const principal = await api<Principal>("/api/v1/principal");
      if (!principal.scopes.includes("control:read") && !principal.scopes.includes("control:write") && !principal.scopes.includes("keys:manage")) {
        clearKey();
        setError("This key cannot read the control plane.");
        return;
      }
      router.replace("/");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Sign-in failed");
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="mx-auto grid min-h-screen max-w-md place-items-center p-6">
      <form onSubmit={submit} className="grid w-full gap-4 rounded-lg border border-zinc-300 bg-white p-6 dark:border-zinc-700 dark:bg-zinc-900">
        <div>
          <p className="text-xs uppercase tracking-[0.16em] text-amber-800 dark:text-amber-500">SurgeFront</p>
          <h1 className="mt-2 text-2xl font-semibold">Sign in with an API key</h1>
          <p className="mt-2 text-sm text-zinc-600 dark:text-zinc-400">The key stays in this tab. It is sent as a bearer token and is not stored on the server as a browser session.</p>
        </div>
        <Field label="API key">
          <Input type="password" autoComplete="off" required value={secret} onChange={(event) => setSecret(event.target.value)} />
        </Field>
        {error ? <Alert>{error}</Alert> : null}
        <Button type="submit" disabled={pending}>
          {pending ? "Checking" : "Continue"}
        </Button>
      </form>
    </div>
  );
}
