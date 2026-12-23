// 从 web 目录执行 node fixtures/build-embedded-preview.mjs；输出受 Git 忽略。
import { build } from "vite";
await build({ build: { outDir: "dist/embedded-fixture", rollupOptions: { input: "fixtures/embedded-preview.html" } } });
