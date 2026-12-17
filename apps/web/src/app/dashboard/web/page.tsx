import { redirect } from "next/navigation";

export default function GlobalWebRedirectPage() {
  redirect("/dashboard/plugins?category=web");
}
