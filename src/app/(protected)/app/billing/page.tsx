import type { Metadata } from "next";
import { RunsnetBillingBoard } from "@/components/dashboard/runsnet-billing-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Billing & Tagihan RunsNet" };

export default async function BillingPage() {
  await requireSession();
  return <RunsnetBillingBoard />;
}
