# TLA+ / TLC Verification Report: ManagedSessionLifecycle

## Primary Specification
- Result: **PASS**
- States generated: `126` | Distinct states: `73` | Depth: `11`

## Negative Mutants (Fault-Injection Checks)

| Mutant | Caught | Violation | Steps |
| --- | --- | --- | --- |
| `cold_without_snapshot` | PASS | `ColdOrApprovalHasSnapshotAnchor` | 4 |
| `discard_on_snapshot_failure` | PASS | `SnapshotFailurePreservesWarmSession` | 4 |
| `duplicate_approval_wakeup` | PASS | `AtMostOneApprovalWinner` | 5 |
| `stale_cleanup_kills_warm` | PASS | `NoStaleCleanupKillsActiveOrWarmSandbox` | 6 |

### Mutant Counterexample: `cold_without_snapshot` (`ColdOrApprovalHasSnapshotAnchor`)
- State 1 (`Initial predicate`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "none" /\ dbState = "queued" /\ dbEpoch = 0 /\ sandboxOwnerEpoch = 0 /\ approvalWinners = 0`
- State 2 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "running" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 3 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "idle_warm" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "waiting" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 4 (`DemoteToIdleColdFail line 107, col 5 to line 121, col 110 of module ManagedSessionLifecycle`): `/\ waitKind = "idle_cold" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 2 /\ snapshotRetry = TRUE /\ hasSnapshot = FALSE /\ sandboxState = "destroyed" /\ dbState = "waiting" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`

### Mutant Counterexample: `discard_on_snapshot_failure` (`SnapshotFailurePreservesWarmSession`)
- State 1 (`Initial predicate`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "none" /\ dbState = "queued" /\ dbEpoch = 0 /\ sandboxOwnerEpoch = 0 /\ approvalWinners = 0`
- State 2 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "running" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 3 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "idle_warm" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "waiting" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 4 (`DemoteToIdleColdFail line 107, col 5 to line 121, col 110 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 2 /\ snapshotRetry = TRUE /\ hasSnapshot = FALSE /\ sandboxState = "destroyed" /\ dbState = "failed" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`

### Mutant Counterexample: `duplicate_approval_wakeup` (`AtMostOneApprovalWinner`)
- State 1 (`Initial predicate`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "none" /\ dbState = "queued" /\ dbEpoch = 0 /\ sandboxOwnerEpoch = 0 /\ approvalWinners = 0`
- State 2 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "running" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 3 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "approval" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = TRUE /\ sandboxState = "destroyed" /\ dbState = "waiting" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 4 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 2 /\ snapshotRetry = FALSE /\ hasSnapshot = TRUE /\ sandboxState = "destroyed" /\ dbState = "queued" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 1`
- State 5 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 2 /\ snapshotRetry = FALSE /\ hasSnapshot = TRUE /\ sandboxState = "destroyed" /\ dbState = "queued" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 2`

### Mutant Counterexample: `stale_cleanup_kills_warm` (`NoStaleCleanupKillsActiveOrWarmSandbox`)
- State 1 (`Initial predicate`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "none" /\ dbState = "queued" /\ dbEpoch = 0 /\ sandboxOwnerEpoch = 0 /\ approvalWinners = 0`
- State 2 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 0 /\ staleCleanupPending = FALSE /\ waitRevision = 0 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "running" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 3 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "idle_warm" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "waiting" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 4 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "queued" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1 /\ approvalWinners = 0`
- State 5 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 1 /\ staleCleanupPending = TRUE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbState = "running" /\ dbEpoch = 2 /\ sandboxOwnerEpoch = 2 /\ approvalWinners = 0`
- State 6 (`Next line 202, col 8 to line 203, col 32 of module ManagedSessionLifecycle`): `/\ waitKind = "none" /\ staleEpoch = 1 /\ staleCleanupPending = FALSE /\ waitRevision = 1 /\ snapshotRetry = FALSE /\ hasSnapshot = FALSE /\ sandboxState = "destroyed" /\ dbState = "running" /\ dbEpoch = 2 /\ sandboxOwnerEpoch = 2 /\ approvalWinners = 0`
