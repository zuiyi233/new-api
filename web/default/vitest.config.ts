import path from "node:path";
import { defineConfig } from "vitest/config";

// Vitest 专用配置：补齐 rsbuild 中的 `@` alias，使组件级测试可解析 src 导入。
// 运行：bun run test:vitest
export default defineConfig({
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  test: {
    environment: "node",
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
