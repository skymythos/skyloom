-- SkyBot Schedule 无界策略规则（Lean 4）
-- 证明对任意自然数输入都成立的调度约束，补足 TLC 有限状态范围的盲区。

def subscriptionMinIntervalSec : Nat := 900
def apiKeyMinIntervalSec : Nat := 60
def minGraceWindowSec : Nat := 60

def effectiveIntervalSec (isPersonalSubscription : Bool) (requestedSec : Nat) : Nat :=
  let floor := if isPersonalSubscription then subscriptionMinIntervalSec else apiKeyMinIntervalSec
  if requestedSec < floor then floor else requestedSec

def effectiveGraceSec (requestedGraceSec : Nat) : Nat :=
  if requestedGraceSec < minGraceWindowSec then minGraceWindowSec else requestedGraceSec

def catchupDispatches (missedOccurrences : Nat) : Nat :=
  if missedOccurrences = 0 then 0 else 1

def collapsedCount (missedOccurrences : Nat) : Nat :=
  if missedOccurrences = 0 then 0 else missedOccurrences - 1

def eligibleForAutoGC (keepRuns : Nat) (ageRank : Nat) (hasRepoChanges : Bool) : Bool :=
  if hasRepoChanges then false else decide (ageRank >= keepRuns)

theorem subscription_min_interval_enforced (req : Nat) :
    effectiveIntervalSec true req >= 900 := by
  unfold effectiveIntervalSec subscriptionMinIntervalSec
  dsimp
  split
  · exact Nat.le_refl 900
  · rename_i h
    exact Nat.le_of_not_lt h

theorem api_key_min_interval_enforced (req : Nat) :
    effectiveIntervalSec false req >= 60 := by
  unfold effectiveIntervalSec apiKeyMinIntervalSec
  dsimp
  split
  · exact Nat.le_refl 60
  · rename_i h
    exact Nat.le_of_not_lt h

theorem grace_window_floor_enforced (req : Nat) :
    effectiveGraceSec req >= 60 := by
  unfold effectiveGraceSec minGraceWindowSec
  split
  · exact Nat.le_refl 60
  · rename_i h
    exact Nat.le_of_not_lt h

theorem catchup_dispatches_at_most_one (missed : Nat) :
    catchupDispatches missed <= 1 := by
  unfold catchupDispatches
  split
  · exact Nat.zero_le 1
  · exact Nat.le_refl 1

theorem catchup_accounting_conserved (missed : Nat) :
    catchupDispatches missed + collapsedCount missed = missed := by
  unfold catchupDispatches collapsedCount
  cases missed with
  | zero => rfl
  | succ n =>
    simp [Nat.add_comm]

theorem dirty_worktree_never_gc_eligible (keepRuns ageRank : Nat) :
    eligibleForAutoGC keepRuns ageRank true = false := by
  rfl

theorem effective_interval_idempotent (isSub : Bool) (req : Nat) :
    effectiveIntervalSec isSub (effectiveIntervalSec isSub req) = effectiveIntervalSec isSub req := by
  unfold effectiveIntervalSec
  cases isSub <;> dsimp <;> split
  · simp [apiKeyMinIntervalSec]
  · simp
  · simp [subscriptionMinIntervalSec]
  · simp
