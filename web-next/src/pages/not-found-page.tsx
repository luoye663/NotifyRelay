import { Link } from "react-router";
import { ArrowLeft } from "lucide-react";
import { Button } from "@/components/ui/button";

export function NotFoundPage() {
  return (
    <div className="flex min-h-[60vh] flex-col items-center justify-center text-center">
      <p className="font-mono text-xs font-medium tracking-wider text-muted-foreground">
        404 / NOT FOUND
      </p>
      <h1 className="mt-2 text-2xl font-semibold tracking-tight text-foreground">
        找不到该页面
      </h1>
      <p className="mt-1.5 text-sm text-muted-foreground">
        地址可能有误，或页面已经被移除。
      </p>
      <Button asChild className="mt-6">
        <Link to="/">
          <ArrowLeft className="size-4" />
          返回概览
        </Link>
      </Button>
    </div>
  );
}
