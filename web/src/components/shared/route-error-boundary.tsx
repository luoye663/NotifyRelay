import { tr } from "@/i18n";
import * as React from "react";
import { AlertTriangle, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";

interface RouteErrorBoundaryProps {
  resetKey: string;
  children: React.ReactNode;
}

interface RouteErrorBoundaryState {
  error: Error | null;
}

export class RouteErrorBoundary extends React.Component<
  RouteErrorBoundaryProps,
  RouteErrorBoundaryState
> {
  state: RouteErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): RouteErrorBoundaryState {
    return { error };
  }

  componentDidUpdate(prevProps: RouteErrorBoundaryProps) {
    if (prevProps.resetKey !== this.props.resetKey && this.state.error) {
      this.setState({ error: null });
    }
  }

  private handleRetry = () => {
    this.setState({ error: null });
  };

  render() {
    if (this.state.error) {
      return (
        <div
          role="alert"
          className="mx-auto my-12 flex max-w-md flex-col items-center rounded-lg border border-border bg-card px-6 py-8 text-center"
        >
          <span className="mb-3 flex size-10 items-center justify-center rounded-full bg-red-50 text-red-600 dark:bg-rose-500/15 dark:text-rose-400">
            <AlertTriangle className="size-5" />
          </span>
          <h2 className="text-sm font-semibold text-foreground">
            {tr("common.pageFailedToRender")}
          </h2>
          <p className="mt-1.5 text-xs text-muted-foreground">
            {this.state.error.message ||
              tr("common.unknownErrorRetryOrRefreshThe")}
          </p>
          <div className="mt-5 flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={this.handleRetry}>
              <RotateCcw className="size-3.5" />
              {tr("common.retry")}
            </Button>
            <Button size="sm" onClick={() => window.location.reload()}>
              {tr("common.refreshPage")}
            </Button>
          </div>
        </div>
      );
    }

    return this.props.children;
  }
}
