"use client";

import { redirect, useParams } from "next/navigation";

// Old bookmarks open the same dialog as a click in the device list.
export default function RunnerRedirect() {
  const { id } = useParams<{ id: string }>();
  redirect(`/dashboard/runners?device=${encodeURIComponent(id)}`);
}
