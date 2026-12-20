# TLA+ / TLC Verification Report: AgentConversationCutover

## Primary Specification
- Result: **PASS**
- States generated: `48` | Distinct states: `38` | Depth: `6`

## Negative Mutants (Fault-Injection Checks)

| Mutant | Caught | Violation | Steps |
| --- | --- | --- | --- |
| `allow_write_during_maintenance` | PASS | `NoSplitBrainWrite` | 3 |
| `skip_journal_replay` | PASS | `NoDataLossAfterCutover` | 4 |

### Mutant Counterexample: `allow_write_during_maintenance` (`NoSplitBrainWrite`)
- State 1 (`Initial predicate`): `/\ pgReplicaLock = "none" /\ journalPending = 0 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = FALSE /\ pgImportedCount = 0 /\ phase = "pre_sqlite" /\ sqliteCommitted = 1`
- State 2 (`StartMaintenanceWindow line 61, col 5 to line 63, col 135 of module AgentConversationCutover`): `/\ pgReplicaLock = "none" /\ journalPending = 0 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = FALSE /\ pgImportedCount = 0 /\ phase = "maintenance_frozen" /\ sqliteCommitted = 1`
- State 3 (`LateWriteDuringMaintenance line 94, col 5 to line 97, col 125 of module AgentConversationCutover`): `/\ pgReplicaLock = "none" /\ journalPending = 0 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = TRUE /\ pgImportedCount = 0 /\ phase = "maintenance_frozen" /\ sqliteCommitted = 1`

### Mutant Counterexample: `skip_journal_replay` (`NoDataLossAfterCutover`)
- State 1 (`Initial predicate`): `/\ pgReplicaLock = "none" /\ journalPending = 1 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = FALSE /\ pgImportedCount = 0 /\ phase = "pre_sqlite" /\ sqliteCommitted = 1`
- State 2 (`StartMaintenanceWindow line 61, col 5 to line 63, col 135 of module AgentConversationCutover`): `/\ pgReplicaLock = "none" /\ journalPending = 1 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = FALSE /\ pgImportedCount = 0 /\ phase = "maintenance_frozen" /\ sqliteCommitted = 1`
- State 3 (`ImportToPostgres line 79, col 5 to line 84, col 118 of module AgentConversationCutover`): `/\ pgReplicaLock = "none" /\ journalPending = 1 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = FALSE /\ pgImportedCount = 1 /\ phase = "pg_imported" /\ sqliteCommitted = 1`
- State 4 (`CutoverToPG line 88, col 5 to line 90, col 135 of module AgentConversationCutover`): `/\ pgReplicaLock = "none" /\ journalPending = 1 /\ turnState = "idle" /\ replayedUnsettledTurn = FALSE /\ splitBrainWrite = FALSE /\ pgImportedCount = 1 /\ phase = "pg_authoritative" /\ sqliteCommitted = 1`
