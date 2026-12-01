"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { clearKey, readKey } from "@/lib/api";

const links = [
  ["/", "Overview"],
  ["/analytics", "Analytics"],
  ["/domains", "Domains"],
  ["/routes", "Routes"],
  ["/upstreams", "Upstreams"],
  ["/policies", "Policies"],
  ["/campaigns", "Campaigns"],
  ["/queues", "Queues"],
  ["/sessions", "Sessions"],
  ["/keys", "API keys"],
  ["/members", "Members"],
  ["/health", "Health"],
  ["/audit", "Audit"],
  ["/settings", "Settings"],
];

export function Shell({ children }: { children: React.ReactNode }) {
  const path = usePathname();
  const router = useRouter();
  const [ready, setReady] = useState(false);
  const [dark, setDark] = useState(true);

  useEffect(() => {
    const theme = localStorage.getItem("sf_theme");
    const next = theme !== "light";
    setDark(next);
    document.documentElement.classList.toggle("dark", next);
    setReady(true);
  }, []);

  useEffect(() => {
    if (!ready) return;
    if (path !== "/sign-in/" && path !== "/sign-in" && !readKey()) router.replace("/sign-in");
  }, [path, ready, router]);

  function toggleTheme() {
    const next = !dark;
    setDark(next);
    document.documentElement.classList.toggle("dark", next);
    localStorage.setItem("sf_theme", next ? "dark" : "light");
  }

  if (!ready) return <main className="p-8 text-sm">Loading the console.</main>;
  if (path === "/sign-in" || path === "/sign-in/") return <main>{children}</main>;
  if (!readKey()) return <main className="p-8 text-sm">Loading the console.</main>;

  return (
    <div className="grid min-h-screen md:grid-cols-[15rem_1fr]">
      <aside className="border-b border-zinc-200 bg-[#ebe6dc] p-4 dark:border-zinc-800 dark:bg-[#171b19] md:border-b-0 md:border-r">
        <div className="mb-6 flex items-center gap-2">
          <span className="h-3 w-3 bg-amber-700" aria-hidden="true" />
          <span className="text-sm font-semibold tracking-wide">SurgeFront</span>
        </div>
        <nav aria-label="Dashboard" className="grid gap-1">
          {links.map(([href, label]) => {
            const current = path === href || path === `${href}/` || (href !== "/" && path.startsWith(href));
            return (
              <Link
                key={href}
                href={href}
                aria-current={current ? "page" : undefined}
                className={current ? "rounded-md bg-zinc-900 px-2 py-1.5 text-sm text-stone-50 dark:bg-stone-100 dark:text-zinc-950" : "rounded-md px-2 py-1.5 text-sm hover:bg-black/5 dark:hover:bg-white/5"}
              >
                {label}
              </Link>
            );
          })}
        </nav>
      </aside>
      <div>
        <header className="flex items-center justify-end gap-2 border-b border-zinc-200 px-4 py-3 dark:border-zinc-800">
          <button type="button" className="text-sm underline-offset-4 hover:underline" onClick={toggleTheme}>
            {dark ? "Light theme" : "Dark theme"}
          </button>
          <button
            type="button"
            className="text-sm underline-offset-4 hover:underline"
            onClick={() => {
              clearKey();
              router.replace("/sign-in");
            }}
          >
            Sign out
          </button>
        </header>
        <div className="mx-auto max-w-6xl p-4 md:p-6">{children}</div>
      </div>
    </div>
  );
}
