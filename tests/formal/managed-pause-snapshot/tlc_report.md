# TLA+ / TLC Verification Report: ManagedPauseSnapshot

## Primary Specification
- Result: **PASS**
- States generated: `39` | Distinct states: `22` | Depth: `6`

## Negative Mutants (Fault-Injection Checks)

| Mutant | Caught | Violation | Steps |
| --- | --- | --- | --- |
| `skip_epoch_check` | PASS | `NoActiveSandboxKilledByStaleCleanup` | 5 |
| `swallow_snapshot_error` | PASS | `WaitingHasValidRecovery` | 3 |

### Mutant Counterexample: `skip_epoch_check` (`NoActiveSandboxKilledByStaleCleanup`)
- State 1 (`Initial predicate`): `/\ staleEpoch = 0 /\ internalPhase = "active" /\ staleCleanupPending = FALSE /\ pauseSupported = FALSE /\ dbStatus = "running" /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1`
- State 2 (`StartParking line 62, col 5 to line 68, col 100 of module ManagedPauseSnapshot`): `/\ staleEpoch = 1 /\ internalPhase = "parking" /\ staleCleanupPending = TRUE /\ pauseSupported = FALSE /\ dbStatus = "running" /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1`
- State 3 (`ParkViaSnapshotSuccess line 82, col 5 to line 89, col 96 of module ManagedPauseSnapshot`): `/\ staleEpoch = 1 /\ internalPhase = "parked" /\ staleCleanupPending = TRUE /\ pauseSupported = FALSE /\ dbStatus = "waiting" /\ hasSnapshot = TRUE /\ sandboxState = "destroyed" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1`
- State 4 (`ResumeRun line 108, col 5 to line 117, col 81 of module ManagedPauseSnapshot`): `/\ staleEpoch = 1 /\ internalPhase = "active" /\ staleCleanupPending = TRUE /\ pauseSupported = FALSE /\ dbStatus = "running" /\ hasSnapshot = TRUE /\ sandboxState = "alive" /\ dbEpoch = 2 /\ sandboxOwnerEpoch = 2`
- State 5 (`StaleDeferCleanup line 123, col 5 to line 131, col 121 of module ManagedPauseSnapshot`): `/\ staleEpoch = 1 /\ internalPhase = "active" /\ staleCleanupPending = FALSE /\ pauseSupported = FALSE /\ dbStatus = "running" /\ hasSnapshot = TRUE /\ sandboxState = "destroyed" /\ dbEpoch = 2 /\ sandboxOwnerEpoch = 2`

### Mutant Counterexample: `swallow_snapshot_error` (`WaitingHasValidRecovery`)
- State 1 (`Initial predicate`): `/\ staleEpoch = 0 /\ internalPhase = "active" /\ staleCleanupPending = FALSE /\ pauseSupported = FALSE /\ dbStatus = "running" /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1`
- State 2 (`StartParking line 62, col 5 to line 68, col 100 of module ManagedPauseSnapshot`): `/\ staleEpoch = 1 /\ internalPhase = "parking" /\ staleCleanupPending = TRUE /\ pauseSupported = FALSE /\ dbStatus = "running" /\ hasSnapshot = FALSE /\ sandboxState = "alive" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1`
- State 3 (`ParkViaSnapshotFail line 95, col 5 to line 104, col 109 of module ManagedPauseSnapshot`): `/\ staleEpoch = 1 /\ internalPhase = "parked" /\ staleCleanupPending = TRUE /\ pauseSupported = FALSE /\ dbStatus = "waiting" /\ hasSnapshot = FALSE /\ sandboxState = "destroyed" /\ dbEpoch = 1 /\ sandboxOwnerEpoch = 1`
