"use client";

import { useParams } from "next/navigation";
import { RunnerDetails } from "@/components/runner-details";

export default function RunnerPage() {
  const { id } = useParams<{ id: string }>();
  return <RunnerDetails id={id} />;
}
