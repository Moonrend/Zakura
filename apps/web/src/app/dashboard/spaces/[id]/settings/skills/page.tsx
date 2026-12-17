"use client";

import { redirect, useParams } from "next/navigation";

export default function SpaceSkillsRedirectPage() {
  const { id } = useParams<{ id: string }>();
  redirect(`/dashboard/spaces/${encodeURIComponent(id)}/settings/plugins?category=skills`);
}
