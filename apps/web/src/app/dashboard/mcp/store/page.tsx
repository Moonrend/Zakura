import { redirect } from "next/navigation";

export default function McpStoreRedirectPage() {
  redirect("/dashboard/plugins?category=mcp");
}
