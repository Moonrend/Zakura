import { redirect } from "next/navigation";

export default async function SpaceMcpRedirectPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  redirect(`/dashboard/spaces/${encodeURIComponent(id)}/settings/plugins?category=mcp`);
}
