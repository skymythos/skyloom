# CodeGraph 查询场景

所有命令都显式传入 `-p <project-root>`。

## 定位实现

```bash
codegraph explore -p <project-root> --max-files 8 "<目标功能；已知符号或文件；寻找定义与主要入口>"
codegraph node -p <project-root> <symbol>
```

## 调用链

```bash
codegraph explore -p <project-root> --max-files 10 "<起点到终点的调用链；锚点 symbol>"
codegraph callers -p <project-root> <symbol>
codegraph callees -p <project-root> <symbol>
```

## 架构梳理

```bash
codegraph files -p <project-root> --max-depth 3 --format grouped
codegraph explore -p <project-root> --max-files 12 "<子系统职责、入口、核心服务、持久化或外部边界>"
```

## 缺陷追踪

```bash
codegraph explore -p <project-root> --max-files 10 "<错误文本或行为；入口；状态变化；追踪可疑调用链>"
codegraph callers -p <project-root> <suspect-symbol>
codegraph callees -p <project-root> <suspect-symbol>
```

## 变更影响

```bash
codegraph impact -p <project-root> --depth 3 <symbol>
codegraph callers -p <project-root> <symbol>
```

## 受影响测试

```bash
printf '%s\n' <changed-files> | codegraph affected -p <project-root> --stdin
```

CodeGraph 结果用于选择候选测试，不替代项目自身的测试规范。
