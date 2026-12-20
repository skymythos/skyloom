inductive RunHealth where
  | healthyRunning
  | lostTimeout
  | capExceeded
  deriving DecidableEq, Repr

/-- Evaluates whether an in-flight scheduled run should keep running, be reclaimed
    after heartbeat loss, or stop due to an optional user-configured cap.
    When `optionalCap = none`, there is NO wall-clock ceiling (24h/48h+ tasks stay alive). -/
def evaluateRunHealth
    (sandboxAlive : Bool)
    (startedAt lastHeartbeat now hbTimeout : Nat)
    (optionalCap : Option Nat) : RunHealth :=
  if !sandboxAlive && now >= lastHeartbeat + hbTimeout then
    .lostTimeout
  else
    match optionalCap with
    | some cap =>
        if now >= startedAt + cap then .capExceeded else .healthyRunning
    | none =>
        .healthyRunning

/-- Unbounded theorem: with `optionalCap = none`, ANY live task — even running 24h, 48h,
    or arbitrarily many ticks — is NEVER killed by a wall-clock timeout. -/
theorem live_long_task_never_timed_out_unbounded
    (startedAt lastHeartbeat now hbTimeout : Nat) :
    evaluateRunHealth true startedAt lastHeartbeat now hbTimeout none = .healthyRunning := by
  simp [evaluateRunHealth]

/-- Unbounded theorem: once the backing sandbox/Turn stops being alive and `hbTimeout`
    has elapsed since `lastHeartbeat`, the run is ALWAYS reclaimed as `.lostTimeout`,
    regardless of how long it ran before dying or whether `optionalCap` is set. -/
theorem dead_sandbox_reclaimed_once_heartbeat_expired
    (startedAt lastHeartbeat now hbTimeout : Nat)
    (optionalCap : Option Nat)
    (hExpired : now >= lastHeartbeat + hbTimeout) :
    evaluateRunHealth false startedAt lastHeartbeat now hbTimeout optionalCap = .lostTimeout := by
  simp [evaluateRunHealth, hExpired]

/-- Unbounded theorem: when an optional cap is configured by the user and the sandbox is alive,
    `.capExceeded` fires if and only if `now >= startedAt + cap`. -/
theorem optional_cap_enforced_iff_exceeded
    (startedAt lastHeartbeat now hbTimeout cap : Nat) :
    evaluateRunHealth true startedAt lastHeartbeat now hbTimeout (some cap) = .capExceeded ↔
      now >= startedAt + cap := by
  simp [evaluateRunHealth]

inductive SandboxLifecycle where
  | hibernated
  | stopped
  | waking
  | ready
  | recoveryRequired
  | deleted
  deriving DecidableEq, Repr

inductive WakeDecision where
  | wakeAndEnqueue
  | enqueueOnly
  | dispatchDirect
  | failClosed
  deriving DecidableEq, Repr

/-- Mirrors Control Plane sandbox dispatch classification:
    both `hibernated` and `stopped` auto-wake; `recoveryRequired` and `deleted` fail closed. -/
def classifyWakeDecision : SandboxLifecycle → WakeDecision
  | .hibernated       => .wakeAndEnqueue
  | .stopped          => .wakeAndEnqueue
  | .waking           => .enqueueOnly
  | .ready            => .dispatchDirect
  | .recoveryRequired => .failClosed
  | .deleted          => .failClosed

theorem hibernated_and_stopped_auto_wake (s : SandboxLifecycle) :
    classifyWakeDecision s = .wakeAndEnqueue ↔ (s = .hibernated ∨ s = .stopped) := by
  cases s <;> simp [classifyWakeDecision]

theorem damaged_sandboxes_fail_closed (s : SandboxLifecycle) :
    classifyWakeDecision s = .failClosed ↔ (s = .recoveryRequired ∨ s = .deleted) := by
  cases s <;> simp [classifyWakeDecision]

inductive TurnTerminal where
  | succeeded
  | failed
  | canceled
  deriving DecidableEq, Repr

inductive McpReport where
  | finding
  | noUpdate
  deriving DecidableEq, Repr

inductive RunOutcome where
  | finding
  | noUpdate
  | failed
  deriving DecidableEq, Repr

inductive TriageState where
  | pendingReview
  | read
  | archived
  deriving DecidableEq, Repr

/-- Reconciles final `(RunOutcome, TriageState)` from the sandbox Turn terminal status,
    optional MCP explicit report (`none` when CP restarted / model didn't call report),
    and the schedule's `autoArchive` setting. -/
def reconcileRunOutcome
    (turn : TurnTerminal)
    (report : Option McpReport)
    (autoArchive : Bool) : RunOutcome × TriageState :=
  match turn with
  | .failed | .canceled => (.failed, .pendingReview)
  | .succeeded =>
      match report with
      | some .noUpdate =>
          if autoArchive then (.noUpdate, .archived) else (.noUpdate, .pendingReview)
      | some .finding => (.finding, .pendingReview)
      | none => (.finding, .pendingReview)

/-- Failures and cancellations NEVER auto-archive regardless of MCP report or `autoArchive`. -/
theorem failed_or_canceled_never_auto_archives
    (turn : TurnTerminal)
    (report : Option McpReport)
    (autoArchive : Bool)
    (hNotOk : turn ≠ .succeeded) :
    reconcileRunOutcome turn report autoArchive = (.failed, .pendingReview) := by
  cases turn <;> simp_all [reconcileRunOutcome]

/-- If Control Plane restarts mid-turn and breaks per-turn MCP (`report = none`),
    a succeeded Turn STILL lands in Inbox as `(.finding, .pendingReview)` — never lost. -/
theorem mcp_loss_fallback_preserves_succeeded_result
    (autoArchive : Bool) :
    reconcileRunOutcome .succeeded none autoArchive = (.finding, .pendingReview) := by
  rfl

/-- Auto-archive hides ONLY explicit `noUpdate` runs when `autoArchive = true`. -/
theorem no_update_archives_iff_flag (autoArchive : Bool) :
    (reconcileRunOutcome .succeeded (some .noUpdate) autoArchive).2 = .archived ↔
      autoArchive = true := by
  cases autoArchive <;> simp [reconcileRunOutcome]

/-- Effective action mode rank (0 = confirm_each, 1 = smart_approval, 2 = automatic)
    never exceeds workspace maximum policy limit. -/
def effectiveActionModeRank (requested workspaceMax : Nat) : Nat :=
  Nat.min requested workspaceMax

theorem effective_action_mode_within_workspace_limit (requested workspaceMax : Nat) :
    effectiveActionModeRank requested workspaceMax ≤ workspaceMax ∧
      (requested ≤ workspaceMax → effectiveActionModeRank requested workspaceMax = requested) := by
  constructor
  · exact Nat.min_le_right requested workspaceMax
  · intro h
    exact Nat.min_eq_left h

/-- Bidirectional read sync (clicking run in Inbox OR opening its conversation in Chat). -/
def markRead : TriageState → TriageState
  | .pendingReview => .read
  | .read          => .read
  | .archived      => .archived

def isUnread : TriageState → Bool
  | .pendingReview => true
  | .read          => false
  | .archived      => false

theorem read_sync_idempotent_and_clears_unread (s : TriageState) :
    markRead (markRead s) = markRead s ∧ isUnread (markRead s) = false := by
  cases s <;> simp [markRead, isUnread]

theorem read_sync_never_unarchives :
    markRead .archived = .archived := by
  rfl
