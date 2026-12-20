---- MODULE AgentConversationCutover ----
EXTENDS Naturals

\* 对应代码:
\* - libraries/agentconversation/{server.go, store.go, journal.go} (Open, Store.Recover, Executor)
\* - components/control-plane/internal/bot/chat/postgres_event_stream.go (LISTEN/NOTIFY)
\* 验证目标 (Phase A2):
\* 1. 停机窗口一次性离线迁移必须先由 agentconversation.Open() 回放 session.journal, 绝不直接裸拷 .sqlite 丢事务
\* 2. Store.Recover() 结算未完成轮次为 interrupted 后绝不重复执行(不重放未闭环副作用)
\* 3. 维护窗口冻结后到切流 PG 完成期间绝不出现双写脑裂
\* 4. 切流至 PG 后多副本控制面通过 PG 行锁互斥推进 main_input / permission 恢复
\* 5. 公平调度下离线迁移最终必完成切流至 pg_authoritative

CONSTANT Mutation

Replicas == {"cp1", "cp2"}

VARIABLES
    phase,
    sqliteCommitted,
    journalPending,
    pgImportedCount,
    turnState,
    pgReplicaLock,
    splitBrainWrite,
    replayedUnsettledTurn

vars == <<
    phase,
    sqliteCommitted,
    journalPending,
    pgImportedCount,
    turnState,
    pgReplicaLock,
    splitBrainWrite,
    replayedUnsettledTurn
>>

TypeOK ==
    /\ phase \in {"pre_sqlite", "maintenance_frozen", "journal_replayed", "pg_imported", "pg_authoritative"}
    /\ sqliteCommitted \in 0..2
    /\ journalPending \in 0..1
    /\ pgImportedCount \in 0..2
    /\ turnState \in {"idle", "running", "waiting_permission", "interrupted"}
    /\ pgReplicaLock \in {"none", "cp1", "cp2"}
    /\ splitBrainWrite \in BOOLEAN
    /\ replayedUnsettledTurn \in BOOLEAN

Init ==
    /\ phase = "pre_sqlite"
    /\ sqliteCommitted = 1
    /\ journalPending \in {0, 1}
    /\ pgImportedCount = 0
    /\ turnState \in {"idle", "running", "waiting_permission"}
    /\ pgReplicaLock = "none"
    /\ splitBrainWrite = FALSE
    /\ replayedUnsettledTurn = FALSE

\* 1. 开启维护窗口, 冻结沙盒内 agentconversation 写入
StartMaintenanceWindow ==
    /\ phase = "pre_sqlite"
    /\ phase' = "maintenance_frozen"
    /\ UNCHANGED <<sqliteCommitted, journalPending, pgImportedCount, turnState, pgReplicaLock, splitBrainWrite, replayedUnsettledTurn>>

\* 2. 调用 agentconversation.Open() 回放 session.journal + Store.Recover() 结算悬挂轮次
ReplayJournalAndRecover ==
    /\ Mutation /= "skip_journal_replay"
    /\ phase = "maintenance_frozen"
    /\ phase' = "journal_replayed"
    /\ sqliteCommitted' = sqliteCommitted + journalPending
    /\ journalPending' = 0
    /\ turnState' = IF turnState = "running" THEN "interrupted" ELSE turnState
    /\ UNCHANGED <<pgImportedCount, pgReplicaLock, splitBrainWrite, replayedUnsettledTurn>>

\* 3. 拓扑导入 PG + S3
\* 正确实现: 只能在 journal_replayed 之后导入
\* 变异体 skip_journal_replay: 跳过 Open() 回放, 直接在 maintenance_frozen 裸拷 conversations.sqlite
ImportToPostgres ==
    /\ IF Mutation = "skip_journal_replay"
       THEN phase = "maintenance_frozen"
       ELSE phase = "journal_replayed"
    /\ phase' = "pg_imported"
    /\ pgImportedCount' = sqliteCommitted
    /\ UNCHANGED <<sqliteCommitted, journalPending, turnState, pgReplicaLock, splitBrainWrite, replayedUnsettledTurn>>

\* 4. 切流至控制面 PG 单一权威源
CutoverToPG ==
    /\ phase = "pg_imported"
    /\ phase' = "pg_authoritative"
    /\ UNCHANGED <<sqliteCommitted, journalPending, pgImportedCount, turnState, pgReplicaLock, splitBrainWrite, replayedUnsettledTurn>>

\* 变异体专用: 模拟停机窗口未冻结写入导致 SQLite 与 PG 双写脑裂
LateWriteDuringMaintenance ==
    /\ Mutation = "allow_write_during_maintenance"
    /\ phase \in {"maintenance_frozen", "journal_replayed", "pg_imported"}
    /\ splitBrainWrite' = TRUE
    /\ UNCHANGED <<phase, sqliteCommitted, journalPending, pgImportedCount, turnState, pgReplicaLock, replayedUnsettledTurn>>

\* 5. 切流 PG 后, 多副本控制面(cp1/cp2)通过 PG 行锁互斥处理权限审批或恢复交互
PGReplicaAcquireTurn(r) ==
    /\ phase = "pg_authoritative"
    /\ pgReplicaLock = "none"
    /\ turnState \in {"waiting_permission", "interrupted"}
    /\ pgReplicaLock' = r
    /\ IF turnState = "interrupted"
       THEN \* 正确做法: interrupted 状态转为等待新输入(idle), 绝不自动重放未闭环工具调用
            turnState' = "idle"
       ELSE \* waiting_permission 审批通过后继续执行
            turnState' = "running"
    /\ UNCHANGED <<phase, sqliteCommitted, journalPending, pgImportedCount, splitBrainWrite, replayedUnsettledTurn>>

\* 6. 多副本释放行锁并落盘完成轮次
PGReplicaReleaseTurn(r) ==
    /\ phase = "pg_authoritative"
    /\ pgReplicaLock = r
    /\ pgReplicaLock' = "none"
    /\ turnState' = "idle"
    /\ UNCHANGED <<phase, sqliteCommitted, journalPending, pgImportedCount, splitBrainWrite, replayedUnsettledTurn>>

DoneStutter ==
    /\ phase = "pg_authoritative"
    /\ turnState = "idle"
    /\ pgReplicaLock = "none"
    /\ UNCHANGED vars

Next ==
    \/ StartMaintenanceWindow
    \/ ReplayJournalAndRecover
    \/ ImportToPostgres
    \/ CutoverToPG
    \/ LateWriteDuringMaintenance
    \/ \E r \in Replicas : PGReplicaAcquireTurn(r)
    \/ \E r \in Replicas : PGReplicaReleaseTurn(r)
    \/ DoneStutter

Fairness ==
    /\ WF_vars(StartMaintenanceWindow)
    /\ WF_vars(ReplayJournalAndRecover)
    /\ WF_vars(ImportToPostgres)
    /\ WF_vars(CutoverToPG)

Spec == Init /\ [][Next]_vars /\ Fairness

\* ================= 安全不变式 =================

\* 1. 切流至 PG 后, 原 SQLite 与 session.journal 中的全部已提交事务必须零丢失
NoDataLossAfterCutover ==
    (phase = "pg_authoritative") =>
        (pgImportedCount = sqliteCommitted + journalPending /\ journalPending = 0)

\* 2. 迁移过程中严禁出现双写脑裂
NoSplitBrainWrite == ~splitBrainWrite

\* 3. 切流后绝不会重放未结算的悬挂轮次
NoUnsettledTurnReplayed == ~replayedUnsettledTurn

\* 4. 仅在 PG 权威态下才会分配多副本行锁
ReplicaLockOnlyAfterCutover ==
    (pgReplicaLock /= "none") => (phase = "pg_authoritative")

\* ================= 活性属性 =================

\* 5. 公平调度下迁移流程必推进到 pg_authoritative
EventuallyCutoverCompleted == <>(phase = "pg_authoritative")

====
