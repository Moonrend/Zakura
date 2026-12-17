import { redirect } from "next/navigation";

export default async function SpaceSkillsRedirectPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  redirect(`/dashboard/spaces/${encodeURIComponent(id)}/settings/plugins?category=skills`);
}
