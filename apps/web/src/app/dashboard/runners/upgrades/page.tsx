import { redirect } from "next/navigation";

// Updates run from the device list and each device's page; old links land on the list.
export default function UpgradesRedirect() {
  redirect("/dashboard/runners");
}
