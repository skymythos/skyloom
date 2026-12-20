# 合入前验收报告

每个待合入提交对应一份报告，路径是 `docs/verification/<full-sha>.json`。`<full-sha>` 是该提交的完整 git sha。

报告是 JSON 对象：

```json
{
  "sha": "<与文件名相同的完整 git sha>",
  "conclusion": "VERIFIED",
  "approvals": ["<评审者标识>"]
}
```

`conclusion` 只允许 `VERIFIED`、`NOT VERIFIED`、`INCONCLUSIVE`。`approvals` 必须是非空字符串数组，至少包含一条评审者标识。文件名中的 sha、JSON 里的 `sha`，以及 `scripts/merge-gate` 的参数必须是同一个完整 sha。

运行 `scripts/merge-gate <head-sha>`。脚本只读这份报告，不读 GitHub，也不看 CI。退出码为 0 表示结论是 `VERIFIED`，并且至少有一条评审通过。以后合入 worker 只有脚本退出码为 0 才能合入。

可选参数 `--body-file` 指向一份本地 PR 正文。给出时，正文必须包含这五个二级标题：对用户的变化、改动前后对比、预览链接、验证方式与日志、风险与待决定事项。缺任一节或正文为空时退出码为 1。这个检查不访问 GitHub。
