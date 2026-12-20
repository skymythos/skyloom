---- MODULE WorkspaceSyncAndSleep ----
EXTENDS Naturals

\* 对应代码:
\* - libraries/workspacesync (Local NVMe + S3 五层隔离双触发增量同步)
\* - components/control-plane/internal/environment (EnvironmentGeneration, incarnation, 分层休眠, 暖池)
\* 验证目标 (Phase A3):
\* 1. 短休眠(Pause) / 长休眠销毁 / 镜像无痛升级重建全程不递增 EnvironmentGeneration
\* 2. 同一工作区绝不出现两个并发运行的活跃 Pod(防双挂)
\* 3. 网络分区产生的僵尸 Pod 即使滞后发请求, 也绝不能用旧 incarnation 推进 S3 manifest_seq
\* 4. 暖池 Pod "只领不还", 绝不会把已服务过 user1 的 Pod 二次分配给 user2
\* 5. 敏感凭据目录(skybot-subscriptions, .ssh)绝不进入可回滚 S3 快照
\* 6. 休眠或销毁前未同步脏文件绝不静默丢失

CONSTANT Mutation

Pods == {"podA", "podB"}

VARIABLES
    envGen,
    dbIncarnation,
    dbManifestSeq,
    activePod,
    podState,
    podIncarnation,
    podDirty,
    podUser,
    s3HasCredsInSnapshot,
    zombieWroteStale,
    userFileLost

vars == <<
    envGen,
    dbIncarnation,
    dbManifestSeq,
    activePod,
    podState,
    podIncarnation,
    podDirty,
    podUser,
    s3HasCredsInSnapshot,
    zombieWroteStale,
    userFileLost
>>

TypeOK ==
    /\ envGen \in 1..2
    /\ dbIncarnation \in 0..2
    /\ dbManifestSeq \in 0..2
    /\ activePod \in {"none", "podA", "podB"}
    /\ podState \in [Pods -> {"warm_clean", "running", "paused", "zombie", "destroyed"}]
    /\ podIncarnation \in [Pods -> 0..2]
    /\ podDirty \in [Pods -> BOOLEAN]
    /\ podUser \in [Pods -> {"none", "user1", "user2"}]
    /\ s3HasCredsInSnapshot \in BOOLEAN
    /\ zombieWroteStale \in BOOLEAN
    /\ userFileLost \in BOOLEAN

Init ==
    /\ envGen = 1
    /\ dbIncarnation = 0
    /\ dbManifestSeq = 0
    /\ activePod = "none"
    /\ podState = [p \in Pods |-> "warm_clean"]
    /\ podIncarnation = [p \in Pods |-> 0]
    /\ podDirty = [p \in Pods |-> FALSE]
    /\ podUser = [p \in Pods |-> "none"]
    /\ s3HasCredsInSnapshot = FALSE
    /\ zombieWroteStale = FALSE
    /\ userFileLost = FALSE

\* 从暖池领取一个干净 Pod 唤醒个人开发机(只领不还)
ClaimFromWarmPool(p) ==
    /\ activePod = "none"
    /\ dbIncarnation < 2
    /\ podState[p] = "warm_clean"
    /\ podUser[p] = "none"
    /\ dbIncarnation' = dbIncarnation + 1
    /\ activePod' = p
    /\ podState' = [podState EXCEPT ![p] = "running"]
    /\ podIncarnation' = [podIncarnation EXCEPT ![p] = dbIncarnation + 1]
    /\ podUser' = [podUser EXCEPT ![p] = "user1"]
    /\ IF Mutation = "bump_env_gen_on_wake" /\ dbIncarnation = 1
       THEN envGen' = 2
       ELSE envGen' = envGen
    /\ UNCHANGED <<dbManifestSeq, podDirty, s3HasCredsInSnapshot, zombieWroteStale, userFileLost>>

\* 用户或 Agent 在本地 NVMe 写入新代码/产出文件(在有界同步轮次内)
WriteLocalNVMe(p) ==
    /\ activePod = p
    /\ podState[p] = "running"
    /\ podDirty[p] = FALSE
    /\ dbManifestSeq < 2
    /\ podDirty' = [podDirty EXCEPT ![p] = TRUE]
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, activePod, podState, podIncarnation, podUser, s3HasCredsInSnapshot, zombieWroteStale, userFileLost>>

\* Turn 结束或周期定时同步: 校验 incarnation 后推进 manifest_seq, 并剥离敏感凭据目录
SyncToS3(p) ==
    /\ activePod = p
    /\ podState[p] = "running"
    /\ podDirty[p] = TRUE
    /\ podIncarnation[p] = dbIncarnation
    /\ dbManifestSeq < 2
    /\ dbManifestSeq' = dbManifestSeq + 1
    /\ podDirty' = [podDirty EXCEPT ![p] = FALSE]
    /\ IF Mutation = "include_creds_in_snapshot"
       THEN s3HasCredsInSnapshot' = TRUE
       ELSE s3HasCredsInSnapshot' = s3HasCredsInSnapshot
    /\ UNCHANGED <<envGen, dbIncarnation, activePod, podState, podIncarnation, podUser, zombieWroteStale, userFileLost>>

\* 短空闲(15-60m): 同步完成后 Pause
ShortIdlePause(p) ==
    /\ activePod = p
    /\ podState[p] = "running"
    /\ podDirty[p] = FALSE
    /\ podState' = [podState EXCEPT ![p] = "paused"]
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, activePod, podIncarnation, podDirty, podUser, s3HasCredsInSnapshot, zombieWroteStale, userFileLost>>

\* 从短休眠秒级恢复
ResumeFromPause(p) ==
    /\ activePod = p
    /\ podState[p] = "paused"
    /\ podState' = [podState EXCEPT ![p] = "running"]
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, activePod, podIncarnation, podDirty, podUser, s3HasCredsInSnapshot, zombieWroteStale, userFileLost>>

\* 长空闲(24h)或镜像无痛升级: 必须先确保脏数据已落 S3, 再销毁 Pod 与 NVMe, 不改 EnvironmentGeneration
LongIdleOrUpgradeDestroy(p) ==
    /\ activePod = p
    /\ podState[p] \in {"running", "paused"}
    /\ (podDirty[p] = FALSE \/ Mutation = "destroy_without_sync")
    /\ IF podDirty[p] = TRUE
       THEN userFileLost' = TRUE
       ELSE userFileLost' = userFileLost
    /\ podState' = [podState EXCEPT ![p] = "destroyed"]
    /\ podDirty' = [podDirty EXCEPT ![p] = FALSE]
    /\ activePod' = "none"
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, podIncarnation, podUser, s3HasCredsInSnapshot, zombieWroteStale>>

\* 网络分区导致旧 Pod 失联(zombie), 控制面摘除 activePod 以便在健康节点拉起新 incarnation
PartitionToZombie(p) ==
    /\ activePod = p
    /\ podState[p] = "running"
    /\ podDirty[p] = FALSE
    /\ dbIncarnation < 2
    /\ podState' = [podState EXCEPT ![p] = "zombie"]
    /\ activePod' = "none"
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, podIncarnation, podDirty, podUser, s3HasCredsInSnapshot, zombieWroteStale, userFileLost>>

\* 失联僵尸 Pod 恢复网络后尝试提交过期 manifest
\* 正确实现: CAS 校验 podIncarnation[p] = dbIncarnation 拒绝写入
\* 变异体 skip_incarnation_cas: 未校验 incarnation 强行推进 manifest_seq
ZombieAttemptsCommit(p) ==
    /\ podState[p] = "zombie"
    /\ podIncarnation[p] < dbIncarnation
    /\ IF Mutation = "skip_incarnation_cas"
       THEN /\ zombieWroteStale' = TRUE
            /\ podState' = [podState EXCEPT ![p] = "destroyed"]
       ELSE /\ zombieWroteStale' = FALSE
            /\ podState' = [podState EXCEPT ![p] = "destroyed"]
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, activePod, podIncarnation, podDirty, podUser, s3HasCredsInSnapshot, userFileLost>>

\* 变异体专用: 模拟暖池错误回收已用 Pod 并分配给另一个用户 user2
ErroneousReusePodForOtherUser(p) ==
    /\ Mutation = "reuse_dirty_pod"
    /\ podState[p] = "destroyed"
    /\ podUser[p] = "user1"
    /\ podUser' = [podUser EXCEPT ![p] = "user2"]
    /\ podState' = [podState EXCEPT ![p] = "running"]
    /\ UNCHANGED <<envGen, dbIncarnation, dbManifestSeq, activePod, podIncarnation, podDirty, s3HasCredsInSnapshot, zombieWroteStale, userFileLost>>

DoneStutter ==
    /\ activePod = "none"
    /\ dbIncarnation = 2
    /\ \A p \in Pods : podState[p] \in {"warm_clean", "destroyed"}
    /\ UNCHANGED vars

Next ==
    \/ \E p \in Pods : ClaimFromWarmPool(p)
    \/ \E p \in Pods : WriteLocalNVMe(p)
    \/ \E p \in Pods : SyncToS3(p)
    \/ \E p \in Pods : ShortIdlePause(p)
    \/ \E p \in Pods : ResumeFromPause(p)
    \/ \E p \in Pods : LongIdleOrUpgradeDestroy(p)
    \/ \E p \in Pods : PartitionToZombie(p)
    \/ \E p \in Pods : ZombieAttemptsCommit(p)
    \/ \E p \in Pods : ErroneousReusePodForOtherUser(p)
    \/ DoneStutter

Spec == Init /\ [][Next]_vars

\* ================= 安全不变式 =================

\* 1. 无论休眠、重建还是镜像升级, EnvironmentGeneration 始终不可变
EnvironmentGenerationImmutable == envGen = 1

\* 2. 绝不同时存在两个运行中 Pod(防双挂)
NoDualActivePods == ~(podState["podA"] = "running" /\ podState["podB"] = "running")

\* 3. 僵尸 Pod 绝不能突破 incarnation CAS 写坏 S3 manifest
NoStaleZombieManifestWrite == ~zombieWroteStale

\* 4. 活跃 Pod 的代际号必与数据库一致
ActivePodMatchesIncarnation ==
    (activePod /= "none") => (podIncarnation[activePod] = dbIncarnation)

\* 5. 敏感凭据目录绝不落入可回滚 S3 快照
NoCredentialInRollbackSnapshot == ~s3HasCredsInSnapshot

\* 6. 暖池 Pod "只领不还", 绝不跨用户复用
WarmPoolNeverCrossTenant == \A p \in Pods : podUser[p] /= "user2"

\* 7. 销毁前未落盘的脏文件绝不静默丢失
NoUserFileLostOnDestroy == ~userFileLost

====
