import { useLayoutEffect, useRef } from "react";
import { useLocation } from "react-router";

// 写请求已经提交，不能通过取消请求撤销。只有发起操作的页面仍在显示时，
// 才允许它用当时的筛选条件刷新列表或修改详情地址。
export function useCurrentView() {
  const location = useLocation();
  const current = useRef<typeof location | null>(null);
  useLayoutEffect(() => {
    current.current = location;
    return () => {
      current.current = null;
    };
  }, [location]);
  return () => current.current === location;
}
