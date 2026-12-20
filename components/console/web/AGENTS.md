# Console Web 跨层同步边界

- **正式路由真源**：以 `src/app.tsx` 及子路由（`fusion-agents/routes.tsx`、`my-ai/my-ai-route.tsx`、`groupchat/groupchat-route.tsx`）为准，不把兼容重定向路由当正式入口。
- **双轨 API 同步**：OpenAPI 改动运行 `pnpm run api:generate:web`；若命中旧接口同步 `src/lib/types.ts`、`src/lib/http-api.ts`、`src/api/operation-map.ts` 及 `src/lib/i18n/` 双语文案。
- **巨页拆分**：`src/pages/workspace-chat-page.tsx` 新逻辑独立提取模块/hook，不继续叠加内联闭包。
- **验证**：`pnpm --dir components/console/web check` + 受影响 Vitest + `build:bundle`。
