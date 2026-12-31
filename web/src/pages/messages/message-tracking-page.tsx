import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { useLocation, useNavigate } from "react-router";
import { PageHeader } from "@/components/shared/page-header";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { DeliveriesPage } from "@/pages/deliveries/deliveries-page";
import { MessagesPage } from "./messages-page";
import { trackingViews } from "./tracking-views";

export function MessageTrackingPage({
  view,
}: {
  view: (typeof trackingViews)[number]["path"];
}) {
  useLocale();
  const navigate = useNavigate();
  const { search } = useLocation();
  const queries = React.useRef(new Map<string, string>());

  React.useEffect(() => {
    // 消息与投递的状态、时间和游标含义不同。切回时恢复各自的列表，不重开弹窗。
    const params = new URLSearchParams(search);
    params.delete("detail");
    queries.current.set(view, params.toString());
  }, [view, search]);

  return (
    <Tabs
      value={view}
      onValueChange={(pathname) =>
        void navigate({ pathname, search: queries.current.get(pathname) ?? "" })
      }
    >
      <PageHeader
        title={tr("common.messages")}
        description={tr("messages.traceRoutingAndDeliveryInvestigateFailures")}
        actions={
          <TabsList aria-label={tr("messages.trackingView")}>
            {trackingViews.map(({ path, label, icon: Icon }) => (
              <TabsTrigger key={path} value={path} className="max-sm:px-2">
                <Icon className="max-sm:hidden" />
                {label}
              </TabsTrigger>
            ))}
          </TabsList>
        }
      />
      {/* 页签退场时仍可能短暂挂载，先卸载旧列表，避免拿新地址的筛选条件请求旧接口。 */}
      {trackingViews.map(({ path }) => (
        <TabsContent key={path} value={path} className="mt-6">
          {view === path &&
            (path === "/messages" ? (
              <MessagesPage />
            ) : (
              <DeliveriesPage
                mode={path === "/dead-letters" ? "dead" : "all"}
              />
            ))}
        </TabsContent>
      ))}
    </Tabs>
  );
}
