---- MODULE ManagedPauseSnapshot ----
EXTENDS Naturals

\* 对应代码:
\* - components/control-plane/internal/execution/managed/service.go (Run, Pause/Resume, writer_epoch)
\* - components/control-plane/internal/execution/managed/manager.go (cleanupRunSandbox)
\* 验证目标 (Phase A1):
\* 1. 旧协程 defer cleanupRunSandbox 绝不能误杀已升代(writer_epoch)的新活跃沙盒
\* 2. 任务进入 waiting(parked) 后必有有效恢复锚点(暂停态沙盒 或 已落盘 S3 快照)
\* 3. 外部状态集合永不泄露内部 parking 过渡态
\* 4. 公平调度下运行中任务最终必进入 waiting / completed / failed

CONSTANT Mutation

VARIABLES
    dbStatus,
    internalPhase,
    dbEpoch,
    sandboxState,
    sandboxOwnerEpoch,
    hasSnapshot,
    staleCleanupPending,
    staleEpoch,
    pauseSupported

vars == <<
    dbStatus,
    internalPhase,
    dbEpoch,
    sandboxState,
    sandboxOwnerEpoch,
    hasSnapshot,
    staleCleanupPending,
    staleEpoch,
    pauseSupported
>>

TypeOK ==
    /\ dbStatus \in {"running", "waiting", "completed", "failed"}
    /\ internalPhase \in {"active", "parking", "parked", "done"}
    /\ dbEpoch \in 1..2
    /\ sandboxState \in {"none", "alive", "paused", "destroyed"}
    /\ sandboxOwnerEpoch \in 0..2
    /\ hasSnapshot \in BOOLEAN
    /\ staleCleanupPending \in BOOLEAN
    /\ staleEpoch \in 0..2
    /\ pauseSupported \in BOOLEAN

Init ==
    /\ dbStatus = "running"
    /\ internalPhase = "active"
    /\ dbEpoch = 1
    /\ sandboxState = "alive"
    /\ sandboxOwnerEpoch = 1
    /\ hasSnapshot = FALSE
    /\ staleCleanupPending = FALSE
    /\ staleEpoch = 0
    /\ pauseSupported \in {TRUE, FALSE}

\* 开始进入内部休眠(parking), 外部状态仍保持 running, 同时可能遗留一个当前 epoch 的 defer 清理协程
StartParking ==
    /\ dbStatus = "running"
    /\ internalPhase = "active"
    /\ sandboxState = "alive"
    /\ internalPhase' = "parking"
    /\ staleCleanupPending' = TRUE
    /\ staleEpoch' = dbEpoch
    /\ UNCHANGED <<dbStatus, dbEpoch, sandboxState, sandboxOwnerEpoch, hasSnapshot, pauseSupported>>

\* 支持 Pause 的 Provider: 暂停沙盒并切换为 waiting + parked
ParkViaPause ==
    /\ internalPhase = "parking"
    /\ pauseSupported = TRUE
    /\ sandboxState = "alive"
    /\ sandboxState' = "paused"
    /\ dbStatus' = "waiting"
    /\ internalPhase' = "parked"
    /\ UNCHANGED <<dbEpoch, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch, pauseSupported>>

\* 不支持 Pause 的 Provider: S3 快照上传成功 -> 销毁沙盒 -> waiting + parked
ParkViaSnapshotSuccess ==
    /\ internalPhase = "parking"
    /\ pauseSupported = FALSE
    /\ sandboxState = "alive"
    /\ hasSnapshot' = TRUE
    /\ sandboxState' = "destroyed"
    /\ dbStatus' = "waiting"
    /\ internalPhase' = "parked"
    /\ UNCHANGED <<dbEpoch, sandboxOwnerEpoch, staleCleanupPending, staleEpoch, pauseSupported>>

\* 不支持 Pause 的 Provider: S3 快照上传失败(超 256MiB 或对象存储故障)
\* 正确实现: 销毁沙盒并置为 failed, 绝不带着空快照进入 waiting
\* 变异体 swallow_snapshot_error: 吞掉快照错误并强行置为 waiting
ParkViaSnapshotFail ==
    /\ internalPhase = "parking"
    /\ pauseSupported = FALSE
    /\ sandboxState = "alive"
    /\ sandboxState' = "destroyed"
    /\ IF Mutation = "swallow_snapshot_error"
       THEN /\ dbStatus' = "waiting"
            /\ internalPhase' = "parked"
       ELSE /\ dbStatus' = "failed"
            /\ internalPhase' = "done"
    /\ UNCHANGED <<dbEpoch, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch, pauseSupported>>

\* 人工回复或事件唤醒: 递增 writer_epoch, 恢复或新建沙盒绑定到新 epoch
ResumeRun ==
    /\ dbStatus = "waiting"
    /\ internalPhase = "parked"
    /\ dbEpoch < 2
    /\ (sandboxState = "paused" \/ hasSnapshot = TRUE)
    /\ dbEpoch' = dbEpoch + 1
    /\ dbStatus' = "running"
    /\ internalPhase' = "active"
    /\ sandboxState' = "alive"
    /\ sandboxOwnerEpoch' = dbEpoch + 1
    /\ UNCHANGED <<hasSnapshot, staleCleanupPending, staleEpoch, pauseSupported>>

\* 旧协程的 defer cleanupRunSandbox 延迟触发(例如在任务已被新 epoch 唤醒恢复运行后)
\* 正确实现: 先校验 staleEpoch = dbEpoch 且状态非活跃恢复中, 过期协程直接丢弃
\* 变异体 skip_epoch_check: 跳过 epoch 校验直接销毁当前活跃沙盒
StaleDeferCleanup ==
    /\ staleCleanupPending = TRUE
    /\ internalPhase = "active"
    /\ staleEpoch < dbEpoch
    /\ staleCleanupPending' = FALSE
    /\ IF Mutation = "skip_epoch_check"
       THEN /\ sandboxState' = "destroyed"
            /\ UNCHANGED <<dbStatus, internalPhase, dbEpoch, sandboxOwnerEpoch, hasSnapshot, staleEpoch, pauseSupported>>
       ELSE /\ sandboxState' = sandboxState
            /\ UNCHANGED <<dbStatus, internalPhase, dbEpoch, sandboxOwnerEpoch, hasSnapshot, staleEpoch, pauseSupported>>

\* 活跃任务正常完成
CompleteRun ==
    /\ dbStatus = "running"
    /\ internalPhase = "active"
    /\ sandboxState = "alive"
    /\ dbStatus' = "completed"
    /\ internalPhase' = "done"
    /\ sandboxState' = "destroyed"
    /\ UNCHANGED <<dbEpoch, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch, pauseSupported>>

\* 终态停滞(避免无意义死锁告警)
DoneStutter ==
    /\ internalPhase \in {"done", "parked"}
    /\ (internalPhase = "done" \/ dbEpoch = 2)
    /\ UNCHANGED vars

Next ==
    \/ StartParking
    \/ ParkViaPause
    \/ ParkViaSnapshotSuccess
    \/ ParkViaSnapshotFail
    \/ ResumeRun
    \/ StaleDeferCleanup
    \/ CompleteRun
    \/ DoneStutter

Fairness ==
    /\ WF_vars(ParkViaPause)
    /\ WF_vars(ParkViaSnapshotSuccess)
    /\ WF_vars(ParkViaSnapshotFail)
    /\ WF_vars(CompleteRun)
    /\ WF_vars(StaleDeferCleanup)

Spec == Init /\ [][Next]_vars /\ Fairness

\* ================= 安全不变式 =================

\* 1. 活跃运行态下沙盒必须存活且归属当前 writer_epoch(绝不能被旧 defer 误杀)
NoActiveSandboxKilledByStaleCleanup ==
    (internalPhase = "active") => (sandboxState = "alive" /\ sandboxOwnerEpoch = dbEpoch)

\* 2. 凡是进入 waiting(parked) 的任务, 必须有 paused 沙盒或 S3 快照作为恢复锚点
WaitingHasValidRecovery ==
    (dbStatus = "waiting" /\ internalPhase = "parked") => (sandboxState = "paused" \/ hasSnapshot = TRUE)

\* 3. 外部可见状态永不暴露内部过渡态
ExternalStatusNeverLeaksParking ==
    dbStatus \in {"running", "waiting", "completed", "failed"}

\* ================= 活性属性 =================

\* 4. 系统不会永远卡死在 parking 过渡态
ParkingAlwaysResolves ==
    [](internalPhase = "parking" => <>(internalPhase \in {"parked", "done"}))

====
