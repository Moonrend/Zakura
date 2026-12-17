import { redirect } from "next/navigation";

export default async function McpServerDetailRedirectPage({
  params,
  searchParams,
}: {
  params: Promise<{ id: string }>;
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const { id } = await params;
  const sp = await searchParams;
  const qs = new URLSearchParams({
    category: "mcp",
    mcp: id,
  });
  if (sp.oauth === "1") {
    qs.set("oauth", "1");
  }
  redirect(`/dashboard/plugins?${qs.toString()}`);
}
