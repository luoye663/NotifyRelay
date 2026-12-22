# NotifyRelay Web

[返回首页](../README.md) · [本地开发](../docs/development.md)

使用 **React 19 + TypeScript + Vite + Tailwind CSS v4 + shadcn/ui (Radix UI) + lucide-react + sonner** 构建的管理控制台前端。

## 开发与构建

```bash
# 安装依赖
pnpm --dir=web install

# 启动开发服务器（默认代理 /api 到 http://127.0.0.1:26548）
make run-web

# 类型检查 / 代码检查 / 单元测试 / 生产构建
pnpm --dir=web run typecheck
pnpm --dir=web run lint
pnpm --dir=web run test --run
pnpm --dir=web run build
```

可通过环境变量 `NOTIFYRELAY_API_TARGET` 指定后端地址。

```bash
NOTIFYRELAY_API_TARGET=http://127.0.0.1:8080 pnpm --dir=web run dev
```
