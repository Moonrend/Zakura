import { redirect } from "next/navigation";

export default function GlobalMemoryRedirectPage() {
  redirect("/dashboard/plugins?category=memory");
}
