import { AuthForm } from "@/components/auth-form";
import { Brand } from "@/components/brand";
import { safeNextPath } from "@/lib/route-guard";

export const metadata = { title: "Masuk - NOC System" };

export default async function LoginPage({
  searchParams,
}: {
  searchParams: Promise<{ [key: string]: string | string[] | undefined }>;
}) {
  const params = await searchParams;
  const next = safeNextPath(params.next);
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-8 px-6 py-12">
      <Brand />
      <AuthForm mode="sign-in" redirectTo={next} allowSignUp={false} />
    </main>
  );
}
