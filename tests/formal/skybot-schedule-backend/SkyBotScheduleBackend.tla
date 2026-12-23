------------------------- MODULE SkyBotScheduleBackend -------------------------
EXTENDS Naturals, FiniteSets

CONSTANTS
    HeartbeatTimeout,
    MaxElapsed,
    MaxSandboxGen,
    MaxRestarts,
    MaxRuns,
    MutantWallClockKillsLongTask,
    MutantIdleHibernatesActiveTurn,
    MutantReconcilerWakesSandbox,
    MutantNoReconcilerDeadlock,
    MutantMcpLossDropsResult,
    MutantAutoArchiveHidesFailure,
    MutantOverlapOverwritesRunning,
    MutantWakeRecoveryRequired

VARIABLES
    sandboxState,         \* "hibernated" | "stopped" | "waking" | "ready" | "recovery_required"
    sandboxGen,           \* 1..MaxSandboxGen
    turnState,            \* "none" | "running" | "succeeded" | "failed" | "canceled"
    runState,             \* "none" | "waking" | "running" | "completed" | "failed"
    runCount,             \* 0..MaxRuns
    runSandboxGen,        \* 0..MaxSandboxGen
    elapsedTicks,         \* 0..MaxElapsed (represents unbounded 24h+ runtime exceeding HeartbeatTimeout)
    silentTicks,          \* 0..HeartbeatTimeout (consecutive missed liveness ticks)
    autoArchive,          \* BOOLEAN
    outcome,              \* "none" | "finding" | "no_update" | "failed"
    triageState,          \* "none" | "pending_review" | "read" | "archived"
    mcpChannelAlive,      \* BOOLEAN (false after CP rolling restart breaks per-turn MCP)
    cpRestarts,           \* 0..MaxRestarts
    overlapViolation,     \* BOOLEAN
    killedLiveLongTask,   \* BOOLEAN
    hibernatedActiveTurn, \* BOOLEAN
    reconcilerWokeBox,    \* BOOLEAN
    wokeRecoveryBox       \* BOOLEAN

vars == <<
    sandboxState, sandboxGen, turnState,
    runState, runCount, runSandboxGen, elapsedTicks, silentTicks,
    autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts,
    overlapViolation, killedLiveLongTask, hibernatedActiveTurn,
    reconcilerWokeBox, wokeRecoveryBox
>>

SandboxStates == {"hibernated", "stopped", "waking", "ready", "recovery_required"}
TurnStates    == {"none", "running", "succeeded", "failed", "canceled"}
RunStates     == {"none", "waking", "running", "completed", "failed"}
Outcomes      == {"none", "finding", "no_update", "failed"}
TriageStates  == {"none", "pending_review", "read", "archived"}

\* Authoritative check: is the sandbox execution backing the current running schedule run dead/lost?
IsSandboxDeadForRun ==
    \/ sandboxState \in {"hibernated", "stopped", "recovery_required"}
    \/ sandboxGen # runSandboxGen
    \/ turnState = "none"

\* Helper: compute triage state from outcome and autoArchive flag.
\* MutantAutoArchiveHidesFailure wrongly archives failures when autoArchive = TRUE.
TriageForOutcome(out, arch) ==
    IF out = "failed" THEN
        IF MutantAutoArchiveHidesFailure /\ arch THEN "archived" ELSE "pending_review"
    ELSE IF out = "no_update" /\ arch THEN
        "archived"
    ELSE
        "pending_review"

TypeOK ==
    /\ sandboxState \in SandboxStates
    /\ sandboxGen \in 1..MaxSandboxGen
    /\ turnState \in TurnStates
    /\ runState \in RunStates
    /\ runCount \in 0..MaxRuns
    /\ runSandboxGen \in 0..MaxSandboxGen
    /\ elapsedTicks \in 0..MaxElapsed
    /\ silentTicks \in 0..HeartbeatTimeout
    /\ autoArchive \in BOOLEAN
    /\ outcome \in Outcomes
    /\ triageState \in TriageStates
    /\ mcpChannelAlive \in BOOLEAN
    /\ cpRestarts \in 0..MaxRestarts
    /\ overlapViolation \in BOOLEAN
    /\ killedLiveLongTask \in BOOLEAN
    /\ hibernatedActiveTurn \in BOOLEAN
    /\ reconcilerWokeBox \in BOOLEAN
    /\ wokeRecoveryBox \in BOOLEAN

Init ==
    /\ sandboxState \in {"hibernated", "stopped", "ready", "recovery_required"}
    /\ sandboxGen = 1
    /\ turnState = "none"
    /\ runState = "none"
    /\ runCount = 0
    /\ runSandboxGen = 0
    /\ elapsedTicks = 0
    /\ silentTicks = 0
    /\ autoArchive \in BOOLEAN
    /\ outcome = "none"
    /\ triageState = "none"
    /\ mcpChannelAlive = TRUE
    /\ cpRestarts = 0
    /\ overlapViolation = FALSE
    /\ killedLiveLongTask = FALSE
    /\ hibernatedActiveTurn = FALSE
    /\ reconcilerWokeBox = FALSE
    /\ wokeRecoveryBox = FALSE

\* ---------------------------------------------------------------------------
\* 1. Control Plane Poller: ClaimDue & Dispatch (with Overlap Guard + Wake)
\* ---------------------------------------------------------------------------

\* Normal claim when no run is active (or previous run already reached terminal state).
PollerClaimAndDispatch ==
    /\ runState \in {"none", "completed", "failed"}
    /\ runCount < MaxRuns
    /\ IF sandboxState = "recovery_required" THEN
           IF MutantWakeRecoveryRequired THEN
               /\ sandboxState' = "waking"
               /\ runState' = "waking"
               /\ runCount' = runCount + 1
               /\ runSandboxGen' = 0
               /\ elapsedTicks' = 0
               /\ silentTicks' = 0
               /\ outcome' = "none"
               /\ triageState' = "none"
               /\ mcpChannelAlive' = TRUE
               /\ wokeRecoveryBox' = TRUE
               /\ UNCHANGED <<sandboxGen, turnState, autoArchive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox>>
           ELSE
               /\ runState' = "failed"
               /\ runCount' = runCount + 1
               /\ runSandboxGen' = 0
               /\ elapsedTicks' = 0
               /\ silentTicks' = 0
               /\ outcome' = "failed"
               /\ triageState' = TriageForOutcome("failed", autoArchive)
               /\ mcpChannelAlive' = TRUE
               /\ UNCHANGED <<sandboxState, sandboxGen, turnState, autoArchive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>
       ELSE IF sandboxState \in {"hibernated", "stopped"} THEN
           \* Mirrors persistColdSandboxIntake -> EnsurePersonalSandbox + SandboxWakeStore
           /\ sandboxState' = "waking"
           /\ runState' = "waking"
           /\ runCount' = runCount + 1
           /\ runSandboxGen' = 0
           /\ elapsedTicks' = 0
           /\ silentTicks' = 0
           /\ outcome' = "none"
           /\ triageState' = "none"
           /\ mcpChannelAlive' = TRUE
           /\ UNCHANGED <<sandboxGen, turnState, autoArchive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>
       ELSE IF sandboxState = "waking" THEN
           /\ runState' = "waking"
           /\ runCount' = runCount + 1
           /\ runSandboxGen' = 0
           /\ elapsedTicks' = 0
           /\ silentTicks' = 0
           /\ outcome' = "none"
           /\ triageState' = "none"
           /\ mcpChannelAlive' = TRUE
           /\ UNCHANGED <<sandboxState, sandboxGen, turnState, autoArchive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>
       ELSE
           \* sandboxState = "ready": direct handoff to personal sandbox Runner
           /\ turnState' = "running"
           /\ runState' = "running"
           /\ runCount' = runCount + 1
           /\ runSandboxGen' = sandboxGen
           /\ elapsedTicks' = 0
           /\ silentTicks' = 0
           /\ outcome' = "none"
           /\ triageState' = "none"
           /\ mcpChannelAlive' = TRUE
           /\ UNCHANGED <<sandboxState, sandboxGen, autoArchive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Next cron period arrives while current run is still waking or running (e.g. 24h+ task!).
\* Safe behavior: skip overlap without disturbing active run. Mutant overwrites active run.
PollerNextPeriodWhileBusy ==
    /\ runState \in {"waking", "running"}
    /\ IF MutantOverlapOverwritesRunning /\ runCount < MaxRuns THEN
           /\ runCount' = runCount + 1
           /\ overlapViolation' = TRUE
           /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runState, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>
       ELSE
           /\ UNCHANGED vars

\* ---------------------------------------------------------------------------
\* 2. SandboxWakeWorker: Finish Wake Handoff or Fail Fast (Timeout / Recovery)
\* ---------------------------------------------------------------------------

WakeWorkerSucceeds ==
    /\ runState = "waking"
    /\ sandboxState = "waking"
    /\ sandboxState' = "ready"
    /\ turnState' = "running"
    /\ runState' = "running"
    /\ runSandboxGen' = sandboxGen
    /\ elapsedTicks' = 0
    /\ silentTicks' = 0
    /\ UNCHANGED <<sandboxGen, runCount, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

WakeWorkerFailsFast ==
    /\ runState = "waking"
    /\ runState' = "failed"
    /\ outcome' = "failed"
    /\ triageState' = TriageForOutcome("failed", autoArchive)
    /\ sandboxState' = IF sandboxState = "waking" THEN "stopped" ELSE sandboxState
    /\ UNCHANGED <<sandboxGen, turnState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* ---------------------------------------------------------------------------
\* 3. Long-Running Execution (24h+ Progress), Idle Reaper, CP Restart & Crash
\* ---------------------------------------------------------------------------

\* Healthy long-running task progresses well beyond HeartbeatTimeout (elapsedTicks -> MaxElapsed)
\* and refreshes liveness heartbeat (silentTicks' = 0).
LiveTaskProgressAndHeartbeat ==
    /\ runState = "running"
    /\ ~IsSandboxDeadForRun
    /\ turnState = "running"
    /\ elapsedTicks < MaxElapsed
    /\ elapsedTicks' = elapsedTicks + 1
    /\ silentTicks' = 0
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runState, runCount, runSandboxGen, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Sandbox idle reaper (service.go observeIdleActivity):
\* Safe: ONLY hibernates when turnState /= "running".
\* MutantIdleHibernatesActiveTurn: wrongly hibernates while a long turn is still active.
SandboxIdleHibernate ==
    /\ sandboxState = "ready"
    /\ (turnState # "running" \/ MutantIdleHibernatesActiveTurn)
    /\ sandboxState' = "hibernated"
    /\ hibernatedActiveTurn' = (hibernatedActiveTurn \/ (turnState = "running"))
    /\ turnState' = IF turnState = "running" THEN "none" ELSE turnState
    /\ UNCHANGED <<sandboxGen, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, reconcilerWokeBox, wokeRecoveryBox>>

\* Control Plane rolling restart mid-run: sandbox Turn keeps running, but per-turn MCP channel breaks.
ControlPlaneRollingRestart ==
    /\ runState = "running"
    /\ cpRestarts < MaxRestarts
    /\ mcpChannelAlive = TRUE
    /\ mcpChannelAlive' = FALSE
    /\ cpRestarts' = cpRestarts + 1
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, triageState, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Unexpected sandbox crash/reboot mid-run: sandboxGen increments and in-flight Turn vanishes.
SandboxCrashAndReboot ==
    /\ runState = "running"
    /\ sandboxState = "ready"
    /\ turnState = "running"
    /\ sandboxGen < MaxSandboxGen
    /\ sandboxGen' = sandboxGen + 1
    /\ turnState' = "none"
    /\ UNCHANGED <<sandboxState, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* ---------------------------------------------------------------------------
\* 4. Turn Completion (Fast Path MCP Report vs Fallback Reconciler)
\* ---------------------------------------------------------------------------

\* Agent finishes its Turn inside the personal sandbox (succeeded / failed / canceled).
SandboxTurnFinishes ==
    /\ runState = "running"
    /\ ~IsSandboxDeadForRun
    /\ turnState = "running"
    /\ turnState' \in {"succeeded", "failed", "canceled"}
    /\ UNCHANGED <<sandboxState, sandboxGen, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Fast Path A: Agent explicitly reports outcome via skybot_schedule_report__v1 when MCP is alive.
McpExplicitReport ==
    /\ runState = "running"
    /\ ~IsSandboxDeadForRun
    /\ turnState = "succeeded"
    /\ mcpChannelAlive = TRUE
    /\ \E reported \in {"finding", "no_update"} :
        /\ runState' = "completed"
        /\ outcome' = reported
        /\ triageState' = TriageForOutcome(reported, autoArchive)
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Fallback Slow Path: ScheduleRunReconciler reads finished Turn from online sandbox
\* (works even when mcpChannelAlive = FALSE after CP rolling restart!).
ReconcilerConvergeFinishedTurn ==
    /\ runState = "running"
    /\ ~IsSandboxDeadForRun
    /\ turnState \in {"succeeded", "failed", "canceled"}
    /\ ~(MutantMcpLossDropsResult /\ ~mcpChannelAlive)
    /\ IF turnState = "succeeded" THEN
           /\ runState' = "completed"
           /\ outcome' = "finding"
           /\ triageState' = TriageForOutcome("finding", autoArchive)
       ELSE
           /\ runState' = "failed"
           /\ outcome' = "failed"
           /\ triageState' = TriageForOutcome("failed", autoArchive)
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* ---------------------------------------------------------------------------
\* 5. Liveness-Based Dead-Run Reclamation (No Short Wall-Clock Kill!)
\* ---------------------------------------------------------------------------

\* Silent tick advances ONLY when the backing sandbox/Turn is actually dead/unmatched.
SilentTickOnDeadSandbox ==
    /\ runState = "running"
    /\ IsSandboxDeadForRun
    /\ silentTicks < HeartbeatTimeout
    /\ silentTicks' = silentTicks + 1
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runState, runCount, runSandboxGen, elapsedTicks, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Reconciler reclaims a dead run once silentTicks reaches HeartbeatTimeout.
\* MutantWallClockKillsLongTask wrongly checks elapsedTicks >= HeartbeatTimeout on a LIVE task!
\* MutantNoReconcilerDeadlock disables reclamation, causing permanent deadlock!
ReconcilerReclaimDeadRun ==
    /\ runState = "running"
    /\ ~MutantNoReconcilerDeadlock
    /\ ( \/ (IsSandboxDeadForRun /\ silentTicks = HeartbeatTimeout)
         \/ (MutantWallClockKillsLongTask /\ ~IsSandboxDeadForRun /\ turnState = "running" /\ elapsedTicks >= HeartbeatTimeout) )
    /\ runState' = "failed"
    /\ outcome' = "failed"
    /\ triageState' = TriageForOutcome("failed", autoArchive)
    /\ killedLiveLongTask' = (killedLiveLongTask \/ (~IsSandboxDeadForRun /\ turnState = "running"))
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, mcpChannelAlive, cpRestarts, overlapViolation, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Read-only reconciler check on hibernated/stopped sandbox must NEVER wake it.
ReconcilerReadOnlyProbe ==
    /\ sandboxState \in {"hibernated", "stopped"}
    /\ MutantReconcilerWakesSandbox
    /\ sandboxState' = "waking"
    /\ reconcilerWokeBox' = TRUE
    /\ UNCHANGED <<sandboxGen, turnState, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, triageState, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, wokeRecoveryBox>>

\* ---------------------------------------------------------------------------
\* 6. User Inbox / Chat Bidirectional Read & Archive Sync
\* ---------------------------------------------------------------------------

UserMarkReadViaInboxOrChat ==
    /\ triageState = "pending_review"
    /\ triageState' = "read"
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

UserArchiveFinding ==
    /\ triageState \in {"pending_review", "read"}
    /\ outcome # "failed"
    /\ triageState' = "archived"
    /\ UNCHANGED <<sandboxState, sandboxGen, turnState, runState, runCount, runSandboxGen, elapsedTicks, silentTicks, autoArchive, outcome, mcpChannelAlive, cpRestarts, overlapViolation, killedLiveLongTask, hibernatedActiveTurn, reconcilerWokeBox, wokeRecoveryBox>>

\* Explicit bounded-horizon idle step ONLY when all runs finished (never while waking/running).
TerminalIdle ==
    /\ runCount = MaxRuns
    /\ runState \in {"none", "completed", "failed"}
    /\ UNCHANGED vars

Next ==
    \/ PollerClaimAndDispatch
    \/ PollerNextPeriodWhileBusy
    \/ WakeWorkerSucceeds
    \/ WakeWorkerFailsFast
    \/ LiveTaskProgressAndHeartbeat
    \/ SandboxIdleHibernate
    \/ ControlPlaneRollingRestart
    \/ SandboxCrashAndReboot
    \/ SandboxTurnFinishes
    \/ McpExplicitReport
    \/ ReconcilerConvergeFinishedTurn
    \/ SilentTickOnDeadSandbox
    \/ ReconcilerReclaimDeadRun
    \/ ReconcilerReadOnlyProbe
    \/ UserMarkReadViaInboxOrChat
    \/ UserArchiveFinding
    \/ TerminalIdle

\* Weak fairness on background workers & reconcilers so liveness holds even after crashes/restarts.
Fairness ==
    /\ WF_vars(WakeWorkerSucceeds \/ WakeWorkerFailsFast)
    /\ WF_vars(ReconcilerConvergeFinishedTurn)
    /\ WF_vars(SilentTickOnDeadSandbox)
    /\ WF_vars(ReconcilerReclaimDeadRun)

Spec == Init /\ [][Next]_vars /\ Fairness

\* ===========================================================================
\* Safety Invariants
\* ===========================================================================

NoOverlapExecution ==
    ~overlapViolation

NeverKillLiveLongRunningTask ==
    ~killedLiveLongTask

NeverHibernateActiveTurn ==
    ~hibernatedActiveTurn

ReconcilerNeverWakesHibernatedSandbox ==
    ~reconcilerWokeBox

RecoveryRequiredNeverAutoWakes ==
    ~wokeRecoveryBox

NoHiddenFailures ==
    (runState = "failed" \/ outcome = "failed") => (triageState # "archived")

\* ===========================================================================
\* Temporal Liveness Properties
\* ===========================================================================

\* A run whose backing sandbox crashed or vanished MUST eventually be reclaimed (no deadlock).
LivenessDeadRunReclaimed ==
    []((runState = "running" /\ IsSandboxDeadForRun) => <>(runState = "failed"))

\* A finished sandbox Turn MUST eventually converge in Control Plane PG (even after CP restart & broken MCP).
LivenessFinishedTurnConverges ==
    []((runState = "running" /\ ~IsSandboxDeadForRun /\ turnState \in {"succeeded", "failed", "canceled"})
        => <>(runState \in {"completed", "failed"}))

\* A waking run MUST eventually either hand off to running or fail fast into Inbox.
LivenessWakingResolves ==
    []((runState = "waking") => <>(runState \in {"running", "failed"}))

=============================================================================
