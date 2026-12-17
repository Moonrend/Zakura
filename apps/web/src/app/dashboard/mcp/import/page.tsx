import { redirect } from "next/navigation";

export default function McpImportRedirectPage() {
  redirect("/dashboard/plugins?category=mcp&add=1");
}
