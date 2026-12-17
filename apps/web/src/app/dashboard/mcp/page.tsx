import { redirect } from "next/navigation";

export default function GlobalMcpRedirectPage() {
  redirect("/dashboard/plugins?category=mcp");
}
