#!/usr/bin/env node
// 仅供离线集成测试：从测试显式指定的仓库 fixture 导入真实 MCP 服务。
await import(process.env.FUSION_TEST_MCP_MODULE);
