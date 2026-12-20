-------------------- MODULE SkyBotScheduleLifecycle --------------------
EXTENDS Naturals

CONSTANTS Mutation

VARIABLES
    enabled,
    owner_sub_valid,
    generation,
    due_backlog,
    claimed_by,
    in_flight,
    active_run_gen,
    active_runs,
    active_provider,
    cp_direct_thread_write,
    mem0_polluted,
    ro_worktrees,
    dirty_worktree_present,
    dirty_worktree_deleted,
    collapsed_replay_count,
    dispatched_stale_gen

vars == <<
    enabled,
    owner_sub_valid,
    generation,
    due_backlog,
    claimed_by,
    in_flight,
    active_run_gen,
    active_runs,
    active_provider,
    cp_direct_thread_write,
    mem0_polluted,
    ro_worktrees,
    dirty_worktree_present,
    dirty_worktree_deleted,
    collapsed_replay_count,
    dispatched_stale_gen
>>

Replicas == {"r1", "r2"}
Providers == {"none", "owner_sub", "fallback_pi"}

Init ==
    /\ enabled = TRUE
    /\ owner_sub_valid = TRUE
    /\ generation = 0
    /\ due_backlog = 0
    /\ claimed_by = "none"
    /\ in_flight = FALSE
    /\ active_run_gen = 0
    /\ active_runs = 0
    /\ active_provider = "none"
    /\ cp_direct_thread_write = FALSE
    /\ mem0_polluted = FALSE
    /\ ro_worktrees = 0
    /\ dirty_worktree_present = FALSE
    /\ dirty_worktree_deleted = FALSE
    /\ collapsed_replay_count = 0
    /\ dispatched_stale_gen = FALSE

TypeOK ==
    /\ enabled \in BOOLEAN
    /\ owner_sub_valid \in BOOLEAN
    /\ generation \in 0..1
    /\ due_backlog \in 0..2
    /\ claimed_by \in {"none"} \cup Replicas
    /\ in_flight \in BOOLEAN
    /\ active_run_gen \in 0..1
    /\ active_runs \in 0..2
    /\ active_provider \in Providers
    /\ cp_direct_thread_write \in BOOLEAN
    /\ mem0_polluted \in BOOLEAN
    /\ ro_worktrees \in 0..2
    /\ dirty_worktree_present \in BOOLEAN
    /\ dirty_worktree_deleted \in BOOLEAN
    /\ collapsed_replay_count \in 0..2
    /\ dispatched_stale_gen \in BOOLEAN

\* 定时器到期：真实时钟不会等上一次执行结束，可能积压多条到期触发（上限 2 条）
AccumulateDueTick ==
    /\ enabled
    /\ due_backlog < 2
    /\ due_backlog' = due_backlog + 1
    /\ collapsed_replay_count' = IF due_backlog = 0 /\ active_runs = 0
                                 THEN 0
                                 ELSE collapsed_replay_count
    /\ UNCHANGED <<enabled, owner_sub_valid, generation, claimed_by, in_flight,
                   active_run_gen, active_runs, active_provider,
                   cp_direct_thread_write, mem0_polluted, ro_worktrees,
                   dirty_worktree_present, dirty_worktree_deleted, dispatched_stale_gen>>

\* 双副本通过 PG 短事务 FOR UPDATE SKIP LOCKED 抢占；同时检查 skip_if_running (~in_flight)
ClaimDueRun(r) ==
    /\ enabled
    /\ due_backlog > 0
    /\ (claimed_by = "none" \/ (Mutation = "double_claim" /\ ~in_flight /\ claimed_by /= r))
    /\ (~in_flight \/ Mutation = "allow_overlap")
    /\ claimed_by' = r
    /\ active_run_gen' = generation
    /\ active_runs' = IF active_runs < 2 THEN active_runs + 1 ELSE 2
    /\ IF Mutation = "unbounded_replay"
       THEN /\ due_backlog' = due_backlog - 1
            /\ collapsed_replay_count' = collapsed_replay_count + 1
       ELSE /\ due_backlog' = 0
            /\ collapsed_replay_count' = 1
    /\ UNCHANGED <<enabled, owner_sub_valid, generation, in_flight, active_provider,
                   cp_direct_thread_write, mem0_polluted, ro_worktrees,
                   dirty_worktree_present, dirty_worktree_deleted, dispatched_stale_gen>>

\* 用户在 Run 尚未派发前修改了规则，generation 递增
EditScheduleBumpGen ==
    /\ generation < 1
    /\ claimed_by /= "none"
    /\ ~in_flight
    /\ generation' = generation + 1
    /\ UNCHANGED <<enabled, owner_sub_valid, due_backlog, claimed_by, in_flight,
                   active_run_gen, active_runs, active_provider,
                   cp_direct_thread_write, mem0_polluted, ro_worktrees,
                   dirty_worktree_present, dirty_worktree_deleted,
                   collapsed_replay_count, dispatched_stale_gen>>

\* 用户撤销个人订阅授权
RevokeSubscription ==
    /\ owner_sub_valid
    /\ owner_sub_valid' = FALSE
    /\ UNCHANGED <<enabled, generation, due_backlog, claimed_by, in_flight,
                   active_run_gen, active_runs, active_provider,
                   cp_direct_thread_write, mem0_polluted, ro_worktrees,
                   dirty_worktree_present, dirty_worktree_deleted,
                   collapsed_replay_count, dispatched_stale_gen>>

\* 派发到用户个人云端沙箱后释放 PG 短事务锁（claimed_by' = "none"），进入 in_flight 执行期
DispatchToSandbox ==
    /\ claimed_by /= "none"
    /\ ~in_flight
    /\ claimed_by' = "none"
    /\ IF active_run_gen /= generation /\ Mutation /= "dispatch_stale_generation"
       THEN \* 规则已更新，丢弃过期触发
            /\ active_runs' = 0
            /\ UNCHANGED <<enabled, owner_sub_valid, generation, due_backlog, in_flight,
                           active_run_gen, active_provider, cp_direct_thread_write,
                           mem0_polluted, ro_worktrees, dirty_worktree_present,
                           dirty_worktree_deleted, collapsed_replay_count, dispatched_stale_gen>>
       ELSE IF ~owner_sub_valid /\ Mutation /= "fallback_on_revoke"
            THEN \* 授权已撤销，显式失败退出，绝不降级平台计费
                 /\ active_runs' = 0
                 /\ UNCHANGED <<enabled, owner_sub_valid, generation, due_backlog, in_flight,
                                active_run_gen, active_provider, cp_direct_thread_write,
                                mem0_polluted, ro_worktrees, dirty_worktree_present,
                                dirty_worktree_deleted, collapsed_replay_count, dispatched_stale_gen>>
            ELSE \* 正常进入执行
                 /\ in_flight' = TRUE
                 /\ active_provider' = IF ~owner_sub_valid THEN "fallback_pi" ELSE "owner_sub"
                 /\ cp_direct_thread_write' = (Mutation = "cp_dual_write_thread")
                 /\ mem0_polluted' = (Mutation = "pollute_mem0")
                 /\ dispatched_stale_gen' = (active_run_gen /= generation)
                 /\ UNCHANGED <<enabled, owner_sub_valid, generation, due_backlog,
                                active_run_gen, active_runs, ro_worktrees,
                                dirty_worktree_present, dirty_worktree_deleted,
                                collapsed_replay_count>>

\* 沙箱执行结束：产出一个干净只读 worktree，或一个带实际仓库改动的脏 worktree
CompleteRunClean ==
    /\ in_flight
    /\ in_flight' = FALSE
    /\ active_runs' = 0
    /\ active_provider' = "none"
    /\ ro_worktrees' = IF ro_worktrees < 2 THEN ro_worktrees + 1 ELSE ro_worktrees
    /\ UNCHANGED <<enabled, owner_sub_valid, generation, due_backlog, claimed_by,
                   active_run_gen, cp_direct_thread_write, mem0_polluted,
                   dirty_worktree_present, dirty_worktree_deleted,
                   collapsed_replay_count, dispatched_stale_gen>>

CompleteRunDirty ==
    /\ in_flight
    /\ ~dirty_worktree_present
    /\ in_flight' = FALSE
    /\ active_runs' = 0
    /\ active_provider' = "none"
    /\ dirty_worktree_present' = TRUE
    /\ UNCHANGED <<enabled, owner_sub_valid, generation, due_backlog, claimed_by,
                   active_run_gen, cp_direct_thread_write, mem0_polluted, ro_worktrees,
                   dirty_worktree_deleted, collapsed_replay_count, dispatched_stale_gen>>

\* 50 GiB PVC 自动清理：只回收超额的干净只读 worktree，绝不动脏 worktree
CleanupWorktrees ==
    /\ (ro_worktrees > 1 \/ (dirty_worktree_present /\ Mutation = "gc_deletes_dirty_worktree"))
    /\ IF ro_worktrees > 1
       THEN ro_worktrees' = 1
       ELSE ro_worktrees' = ro_worktrees
    /\ IF dirty_worktree_present /\ Mutation = "gc_deletes_dirty_worktree"
       THEN /\ dirty_worktree_present' = FALSE
            /\ dirty_worktree_deleted' = TRUE
       ELSE UNCHANGED <<dirty_worktree_present, dirty_worktree_deleted>>
    /\ UNCHANGED <<enabled, owner_sub_valid, generation, due_backlog, claimed_by,
                   in_flight, active_run_gen, active_runs, active_provider,
                   cp_direct_thread_write, mem0_polluted, collapsed_replay_count,
                   dispatched_stale_gen>>

Next ==
    \/ AccumulateDueTick
    \/ \E r \in Replicas : ClaimDueRun(r)
    \/ EditScheduleBumpGen
    \/ RevokeSubscription
    \/ DispatchToSandbox
    \/ CompleteRunClean
    \/ CompleteRunDirty
    \/ CleanupWorktrees

Spec ==
    /\ Init
    /\ [][Next]_vars
    /\ WF_vars(DispatchToSandbox)
    /\ WF_vars(CompleteRunClean)
    /\ WF_vars(CleanupWorktrees)

\* ---- 安全不变量 ----
NoDoubleClaimOrOverlap ==
    active_runs <= 1

NoSilentFallback ==
    active_provider /= "fallback_pi"

BoundedCatchUpCollapse ==
    collapsed_replay_count <= 1

RunnerSingleWriter ==
    ~cp_direct_thread_write

DirtyWorktreeProtected ==
    ~dirty_worktree_deleted

NoMem0Pollution ==
    ~mem0_polluted

NoStaleGenerationDispatch ==
    ~dispatched_stale_gen

\* ---- 活性属性 ----
ClaimedRunEventuallyCompletes ==
    (active_runs > 0) ~> (active_runs = 0)

CleanWorktreeExcessEventuallyGCd ==
    (ro_worktrees > 1) ~> (ro_worktrees <= 1)

=============================================================================
