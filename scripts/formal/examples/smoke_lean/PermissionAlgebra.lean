-- 冒烟证明：权限优先级（deny > ask > allow）与 ActionMode 工作区上限收敛代数。

inductive Decision where
  | deny
  | ask
  | allow
  deriving DecidableEq, Repr

def evaluatePermission (denied asked allowed : Bool) : Decision :=
  if denied then Decision.deny
  else if asked then Decision.ask
  else if allowed then Decision.allow
  else Decision.deny

theorem deny_always_wins (asked allowed : Bool) :
    evaluatePermission true asked allowed = Decision.deny := by
  rfl

theorem ask_overrides_allow (allowed : Bool) :
    evaluatePermission false true allowed = Decision.ask := by
  rfl

inductive ActionMode where
  | confirmEach
  | smartApproval
  | automatic
  deriving DecidableEq, Repr

def modeRank : ActionMode → Nat
  | ActionMode.confirmEach => 0
  | ActionMode.smartApproval => 1
  | ActionMode.automatic => 2

def effectiveMode (requested workspaceMax : ActionMode) : ActionMode :=
  if modeRank requested ≤ modeRank workspaceMax then requested else workspaceMax

theorem effective_never_exceeds_max (req maxMode : ActionMode) :
    modeRank (effectiveMode req maxMode) ≤ modeRank maxMode := by
  cases req <;> cases maxMode <;> decide

theorem effective_idempotent (req maxMode : ActionMode) :
    effectiveMode (effectiveMode req maxMode) maxMode = effectiveMode req maxMode := by
  cases req <;> cases maxMode <;> rfl
