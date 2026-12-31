import { useLocale, tr } from "@/i18n";
import { Link } from "react-router";
import { ArrowLeft } from "lucide-react";
import { Button } from "@/components/ui/button";

export function NotFoundPage() {
  useLocale();
  return (
    <div className="flex min-h-[60vh] flex-col items-center justify-center text-center">
      <p className="font-mono text-xs font-medium tracking-wider text-muted-foreground">
        404 / NOT FOUND
      </p>
      <h1 className="mt-2 text-2xl font-semibold text-foreground">
        {tr("not-found-page.pageNotFound")}
      </h1>
      <p className="mt-1.5 text-sm text-muted-foreground">
        {tr("not-found-page.checkTheAddressThisPageMay")}
      </p>
      <Button asChild className="mt-6">
        <Link to="/">
          <ArrowLeft className="size-4" />
          {tr("not-found-page.backToOverview")}
        </Link>
      </Button>
    </div>
  );
}
