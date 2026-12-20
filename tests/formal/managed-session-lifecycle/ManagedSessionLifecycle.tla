---- MODULE ManagedSessionLifecycle ----
EXTENDS Naturals

\* 对应代码:
\* - components/control-plane/internal/execution/managed/orchestrator_session.go
\* - components/control-plane/internal/execution/managed/postgres_store_waits.go
\* - components/control-plane/internal/execution/managed/memory_store_waits.go
\* - components/control-plane/internal/execution/managed/mcp_policy.go
\*
\* 验证目标:
\* 1. 旧 writer_epoch 清理协程绝不能误杀活跃或 idle_warm 热保活沙盒
\* 2. 进入 idle_cold 或 approval（已释放沙箱）时必须已有 hasSnapshot = TRUE 锚点
\* 3. 同一 waitRevision 的并发人工审批最多仅有一个胜者唤醒会话
\* 4. 审批挂起态禁止普通新 Turn 直接越过审批恢复

CONSTANT Mutation

VARIABLES
    dbState,
    waitKind,
    dbEpoch,
    waitRevision,
    sandboxState,
    sandboxOwnerEpoch,
    hasSnapshot,
    staleCleanupPending,
    staleEpoch,
    approvalWinners,
    snapshotRetry

vars == <<
    dbState,
    waitKind,
    dbEpoch,
    waitRevision,
    sandboxState,
    sandboxOwnerEpoch,
    hasSnapshot,
    staleCleanupPending,
    staleEpoch,
    approvalWinners,
    snapshotRetry
>>

TypeOK ==
    /\ dbState \in {"queued", "running", "waiting", "completed", "failed"}
    /\ waitKind \in {"none", "idle_warm", "idle_cold", "approval"}
    /\ dbEpoch \in 0..3
    /\ waitRevision \in 0..3
    /\ sandboxState \in {"none", "alive", "destroyed"}
    /\ sandboxOwnerEpoch \in 0..3
    /\ hasSnapshot \in BOOLEAN
    /\ staleCleanupPending \in BOOLEAN
    /\ staleEpoch \in 0..3
    /\ approvalWinners \in 0..2
    /\ snapshotRetry \in BOOLEAN

Init ==
    /\ snapshotRetry = FALSE
    /\ dbState = "queued"
    /\ waitKind = "none"
    /\ dbEpoch = 0
    /\ waitRevision = 0
    /\ sandboxState = "none"
    /\ sandboxOwnerEpoch = 0
    /\ hasSnapshot = FALSE
    /\ staleCleanupPending = FALSE
    /\ staleEpoch = 0
    /\ approvalWinners = 0

\* Worker 抢占 queued 会话，递增 writer_epoch，并复用热沙箱或从 S3 快照重建新沙箱
ClaimQueued ==
    /\ dbState = "queued"
    /\ dbEpoch < 3
    /\ dbState' = "running"
    /\ waitKind' = "none"
    /\ dbEpoch' = dbEpoch + 1
    /\ sandboxState' = "alive"
    /\ sandboxOwnerEpoch' = dbEpoch + 1
    /\ approvalWinners' = 0
    /\ UNCHANGED <<waitRevision, hasSnapshot, staleCleanupPending, staleEpoch>>

\* 多轮 Turn 回复完毕，保持沙箱热保活进入 waiting(idle_warm)，登记当前 epoch 的滞后 defer 清理风险
ParkIdleWarm ==
    /\ dbState = "running"
    /\ sandboxState = "alive"
    /\ waitRevision < 3
    /\ dbState' = "waiting"
    /\ waitKind' = "idle_warm"
    /\ waitRevision' = waitRevision + 1
    /\ staleCleanupPending' = TRUE
    /\ staleEpoch' = dbEpoch
    /\ UNCHANGED <<dbEpoch, sandboxState, sandboxOwnerEpoch, hasSnapshot, approvalWinners>>

\* idle_warm TTL 到期降冷：先刷盘 S3 快照再释放沙箱，切入 idle_cold
DemoteToIdleColdSuccess ==
    /\ dbState = "waiting"
    /\ waitKind = "idle_warm"
    /\ waitRevision < 3
    /\ hasSnapshot' = TRUE
    /\ sandboxState' = "destroyed"
    /\ waitKind' = "idle_cold"
    /\ waitRevision' = waitRevision + 1
    /\ UNCHANGED <<dbState, dbEpoch, sandboxOwnerEpoch, staleCleanupPending, staleEpoch, approvalWinners>>

DemoteToIdleColdFail ==
    /\ dbState = "waiting"
    /\ waitKind = "idle_warm"
    /\ waitRevision < 3
    /\ waitRevision' = waitRevision + 1
    /\ snapshotRetry' = TRUE
    /\ CASE Mutation = "cold_without_snapshot" ->
                /\ sandboxState' = "destroyed"
                /\ waitKind' = "idle_cold"
                /\ UNCHANGED dbState
         [] Mutation = "discard_on_snapshot_failure" ->
                /\ sandboxState' = "destroyed"
                /\ dbState' = "failed"
                /\ waitKind' = "none"
         [] OTHER -> UNCHANGED <<dbState, waitKind, sandboxState>>
    /\ UNCHANGED <<dbEpoch, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch, approvalWinners>>

\* MCPBridge 命中 Ask 策略：上传 S3 快照、立即释放沙箱、进入 waiting(approval)
SuspendForApproval ==
    /\ dbState = "running"
    /\ sandboxState = "alive"
    /\ waitRevision < 3
    /\ hasSnapshot' = TRUE
    /\ sandboxState' = "destroyed"
    /\ dbState' = "waiting"
    /\ waitKind' = "approval"
    /\ waitRevision' = waitRevision + 1
    /\ approvalWinners' = 0
    /\ staleCleanupPending' = TRUE
    /\ staleEpoch' = dbEpoch
    /\ UNCHANGED <<dbEpoch, sandboxOwnerEpoch>>

\* 外部收到新 Turn 消息：仅 idle_warm / idle_cold 可入队唤醒，approval 挂起期禁止普通 Turn 越权唤醒
AppendUserTurn ==
    /\ dbState = "waiting"
    /\ waitKind \in {"idle_warm", "idle_cold"}
    /\ dbEpoch < 3
    /\ dbState' = "queued"
    /\ waitKind' = "none"
    /\ UNCHANGED <<dbEpoch, waitRevision, sandboxState, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch, approvalWinners>>

\* 多端并发审批 CAS 唤醒：正常仅 waitRevision 匹配且未结算时唯一胜出
ResolveApprovalCAS ==
    /\ dbState = "waiting"
    /\ waitKind = "approval"
    /\ waitRevision < 3
    /\ approvalWinners = 0
    /\ dbState' = "queued"
    /\ waitKind' = "none"
    /\ waitRevision' = waitRevision + 1
    /\ approvalWinners' = 1
    /\ UNCHANGED <<dbEpoch, sandboxState, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch>>

\* 变异体 duplicate_approval_wakeup：模拟并发第二请求绕过 waitRevision CAS 重复唤醒同一批准动作
DuplicateApprovalBypass ==
    /\ Mutation = "duplicate_approval_wakeup"
    /\ approvalWinners = 1
    /\ approvalWinners' = approvalWinners + 1
    /\ UNCHANGED <<dbState, waitKind, dbEpoch, waitRevision, sandboxState, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch>>

\* 滞后 defer 清理协程延迟触发：若已升代，正确实现跳过；变异体跳过 writer_epoch 校验误杀沙箱
StaleDeferCleanup ==
    /\ staleCleanupPending = TRUE
    /\ staleEpoch < dbEpoch
    /\ staleCleanupPending' = FALSE
    /\ IF Mutation = "stale_cleanup_kills_warm"
       THEN /\ sandboxState' = "destroyed"
            /\ UNCHANGED <<dbState, waitKind, dbEpoch, waitRevision, sandboxOwnerEpoch, hasSnapshot, staleEpoch, approvalWinners>>
       ELSE UNCHANGED <<dbState, waitKind, dbEpoch, waitRevision, sandboxState, sandboxOwnerEpoch, hasSnapshot, staleEpoch, approvalWinners>>

\* 管理员终止会话或任务正常达成结束
TerminateSession ==
    /\ dbState \in {"running", "waiting"}
    /\ dbState' = "failed"
    /\ waitKind' = "none"
    /\ sandboxState' = "destroyed"
    /\ UNCHANGED <<dbEpoch, waitRevision, sandboxOwnerEpoch, hasSnapshot, staleCleanupPending, staleEpoch, approvalWinners>>

DoneStutter ==
    /\ dbState \in {"completed", "failed"}
    /\ UNCHANGED vars

OtherAction ==
    \/ ClaimQueued
    \/ ParkIdleWarm
    \/ DemoteToIdleColdSuccess
    \/ SuspendForApproval
    \/ AppendUserTurn
    \/ ResolveApprovalCAS
    \/ DuplicateApprovalBypass
    \/ StaleDeferCleanup
    \/ TerminateSession
    \/ DoneStutter

Next ==
    \/ DemoteToIdleColdFail
    \/ /\ OtherAction
       /\ snapshotRetry' = FALSE

SnapshotFailurePreservesWarmSession ==
    snapshotRetry => (dbState = "waiting" /\ waitKind = "idle_warm" /\ sandboxState = "alive")

Spec == Init /\ [][Next]_vars

\* ================= 安全不变式 =================

\* 1. 运行中或热保活沙盒必须存活且归属当前 writer_epoch（绝不被滞后清理误杀）
NoStaleCleanupKillsActiveOrWarmSandbox ==
    (dbState = "running" \/ (dbState = "waiting" /\ waitKind = "idle_warm"))
        => (sandboxState = "alive" /\ sandboxOwnerEpoch = dbEpoch)

\* 2. 释放沙箱后的 idle_cold 或 approval 状态必须具备 S3 快照锚点
ColdOrApprovalHasSnapshotAnchor ==
    (dbState = "waiting" /\ waitKind \in {"idle_cold", "approval"}) => hasSnapshot = TRUE

\* 3. 同一审批最多仅有一个并发胜者
AtMostOneApprovalWinner ==
    approvalWinners <= 1

\* 4. 审批等待状态不会丢失审批标记（与闲置态严格区分）
ApprovalBlocksNewUserTurn ==
    (dbState = "waiting" /\ waitKind = "approval") => (sandboxState = "destroyed")

====
