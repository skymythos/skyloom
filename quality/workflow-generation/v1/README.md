# Workflow generation v1 评测规格基础

`case.schema.json` 与 `run-matrix.schema.json` 定义单项合同和明确声明的模型 × 协议 × 执行能力组合。`validate.py` 检查结构、ID、正反向归类、开发/保留边界、G1/G5/G6 独立标注方式、重复组合及首版发布数量。示例目录只有两个合成开发案例和一个合成矩阵组合；它们用于证明校验器可运行，**不是**已采集、审核或执行的正式样本。

校验器依赖 `requirements.txt` 中固定的 `jsonschema` 版本。运行开发规格校验：

```sh
python3 quality/workflow-generation/v1/validate.py
```

准备真实发布集时，把 24 × 5 个正向 CaseSpec、8 × 5 个反向 CaseSpec 和实际声明的组合放在独立目录，将 `provenance.status` 标为 `reviewed`，再运行：

```sh
python3 quality/workflow-generation/v1/validate.py --case-dir <case-directory> --matrix <run-matrix.json> --release
```

发布模式要求完整 120/40 个 ID、固定分组及已审核来源，拒绝示例。结构校验不能证明输入、目标快照、rubric 或语义裁决真实有效；这些引用必须由受控证据存储和人工审核兑现。当前未完成两名盲评者的标注与分歧裁决，也未运行 Planner 或 Runner，未产生实际 request/attempt、费用或通过率报告。发布报告还需独立校对这些原始记录，不能由规格通过推断成功率。
