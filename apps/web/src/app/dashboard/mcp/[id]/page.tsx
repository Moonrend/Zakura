"use client";

import { redirect, useParams, useSearchParams } from "next/navigation";

export default function McpServerDetailRedirectPage() {
  const { id } = useParams<{ id: string }>();
  const sp = useSearchParams();
  const qs = new URLSearchParams({
    category: "mcp",
    mcp: id,
  });
  if (sp.get("oauth") === "1") {
    qs.set("oauth", "1");
  }
  redirect(`/dashboard/plugins?${qs.toString()}`);
}
