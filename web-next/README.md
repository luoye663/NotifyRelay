# NotifyRelay Web Next

使用 **React 19 + TypeScript + Vite + Tailwind CSS v4 + shadcn/ui (Radix UI) + lucide-react + sonner** 重构的新版管理控制台前端。

## 开发与构建

```bash
# 安装依赖
pnpm --dir=web-next install

# 启动开发服务器（默认代理 /api 到 http://127.0.0.1:26548）
make run-web-next

# 类型检查 / 代码检查 / 单元测试 / 生产构建
pnpm --dir=web-next run typecheck
pnpm --dir=web-next run lint
pnpm --dir=web-next run test --run
pnpm --dir=web-next run build
```

可通过环境变量 `NOTIFYRELAY_API_TARGET` 指定后端地址：

```bash
NOTIFYRELAY_API_TARGET=http://127.0.0.1:8080 pnpm --dir=web-next run dev
```
