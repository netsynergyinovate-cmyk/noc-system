import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { BillingOpsSection } from "@/components/dashboard/billing-ops-board";
import { billingSection } from "@/lib/dashboard/billing-sections";
import { requirePermission, requireSession } from "@/lib/session";

type Props = { params: Promise<{ section: string }>; searchParams: Promise<{ [key: string]: string | string[] | undefined }> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const s = billingSection((await params).section);
  return { title: s ? `Billing · ${s.label}` : "Billing" };
}

export default async function BillingSectionPage({ params, searchParams }: Props) {
  const s = billingSection((await params).section);
  if (!s) notFound();
  if (s.manage) await requirePermission({ billing: ["manage"] });
  else await requireSession();
  const invoice = (await searchParams).invoice;
  return <BillingOpsSection slug={s.slug} invoice={typeof invoice === "string" ? invoice : ""} />;
}
