# Fusion Ministack 派生镜像

Ministack 1.4.3 的 `_load_persisted_bucket` 会把空目录提前当作不存在的 bucket 跳过，导致账户目录中的空 bucket 无法恢复。派生镜像只让账户目录加载路径显式启用 `restore_empty`，使原有 `scoped_key` 流程继续创建 bucket；旧版平铺目录仍保持原来的空迁移残留过滤，不把历史遗留目录复活为桶。

基础镜像固定为 `ghcr.io/ministackorg/ministack:1.4.3@sha256:22a278f078f5f88b3437abd1a4daea101bbb1b3d5d7e35353c39029a6ade09e0`。构建时仅对镜像内 `/opt/ministack/ministack/services/s3.py` 应用三处精确转换；不安装依赖、不启动服务、不改变数据格式、上游其余代码、原入口点或运行身份。补丁脚本要求目标原文及调用入口唯一且位于目标函数内，并在写入前检查 Python 语法。

在仓库根目录构建：

```bash
deploy/images/build-ministack.sh localhost:5001/fusion-ministack:empty-bucket-recovery-v1
python3 deploy/images/test-ministack-persistence.py \
  --image localhost:5001/fusion-ministack:empty-bucket-recovery-v1 \
  --log-dir output/ministack-persistence
```

构建脚本只复制两项构建输入到独立临时目录，并把其 SHA256 记录到镜像标签，不要求暂存或提交工作区。回归会在独立临时数据目录执行两轮真实 SIGKILL，校验任意空桶恢复、非空桶对象内容/ETag/类型保持、已删除桶不复活，结束清理测试容器。

发布时推送到安装点镜像仓库，用返回的不可变 digest 覆盖私密 Helm values 的 `ministack.image`，保留原有 Secret、PVC 和数据。其他服务镜像与 Runtime catalog 无需更新。不能只修改上游 tag 或重跑 bucket 初始化 Job 来代替恢复修复。补丁只恢复与原加载器相同的 bucket/对象事实，不承诺上游仅在 shutdown 保存的任意 ACL、policy 等内存元数据在断电后完整恢复。

升级基础镜像时，必须重新核对补丁原文是否仍唯一、是否仍位于目标函数，并确认修复行为；若上游代码已变化，脚本会明确失败，需重新评估后更新补丁。
