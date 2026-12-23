# TLA+ / TLC Verification Report: AGYSubscriptionCompliance

## Primary Specification
- Result: **PASS**
- States generated: `54` | Distinct states: `22` | Depth: `10`

## Negative Mutants (Fault-Injection Checks)

| Mutant | Caught | Violation | Steps |
| --- | --- | --- | --- |
| `allow_saas_agy` | PASS | `NoSaaSConsumerAGY` | 2 |
| `concurrent_logout_during_turn` | PASS | `ProfileLockAndRevisionIsolation` | 6 |
| `fallback_to_pi` | PASS | `StrictAGYRuntimeOnly` | 4 |
| `inherit_gemini_api_key` | PASS | `NoTaintedEnvLaunch` | 4 |
| `reuse_stale_revision` | PASS | `ProfileLockAndRevisionIsolation` | 4 |
| `skip_callback_state_check` | PASS | `OAuthCallbackStateMatch` | 3 |
| `skip_group_guard` | PASS | `SingleOwnerNonGroupOnly` | 2 |

### Mutant Counterexample: `allow_saas_agy` (`NoSaaSConsumerAGY`)
- State 1 (`Initial predicate`): `/\ topology = "saas" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "saas" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`

### Mutant Counterexample: `concurrent_logout_during_turn` (`ProfileLockAndRevisionIsolation`)
- State 1 (`Initial predicate`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 3 (`CompleteLogin line 75, col 5 to line 81, col 136 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 1`
- State 4 (`StartTurn line 92, col 5 to line 110, col 114 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "agy" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 1 /\ rwlock = 1 /\ profile_rev = 1`
- State 5 (`RequestLogout line 122, col 5 to line 125, col 167 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "agy" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = TRUE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 1 /\ rwlock = 1 /\ profile_rev = 1`
- State 6 (`ExecuteLogout line 129, col 5 to line 134, col 138 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "agy" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 1 /\ rwlock = 1 /\ profile_rev = 1`

### Mutant Counterexample: `fallback_to_pi` (`StrictAGYRuntimeOnly`)
- State 1 (`Initial predicate`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 3 (`CompleteLogin line 75, col 5 to line 81, col 136 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 1`
- State 4 (`StartTurn line 92, col 5 to line 110, col 114 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "pi" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 1 /\ rwlock = 1 /\ profile_rev = 1`

### Mutant Counterexample: `inherit_gemini_api_key` (`NoTaintedEnvLaunch`)
- State 1 (`Initial predicate`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 3 (`CompleteLogin line 75, col 5 to line 81, col 136 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 1`
- State 4 (`StartTurn line 92, col 5 to line 110, col 114 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "agy" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = TRUE /\ turn_rev = 1 /\ rwlock = 1 /\ profile_rev = 1`

### Mutant Counterexample: `reuse_stale_revision` (`ProfileLockAndRevisionIsolation`)
- State 1 (`Initial predicate`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 3 (`CompleteLogin line 75, col 5 to line 81, col 136 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 1`
- State 4 (`StartTurn line 92, col 5 to line 110, col 114 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "agy" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 1 /\ profile_rev = 1`

### Mutant Counterexample: `skip_callback_state_check` (`OAuthCallbackStateMatch`)
- State 1 (`Initial predicate`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 3 (`CompleteLogin line 75, col 5 to line 81, col 136 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "connected" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = FALSE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 1`

### Mutant Counterexample: `skip_group_guard` (`SingleOwnerNonGroupOnly`)
- State 1 (`Initial predicate`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "signed_out" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = FALSE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
- State 2 (`StartLogin line 63, col 5 to line 71, col 150 of module AGYSubscriptionCompliance`): `/\ topology = "private" /\ turn_runtime = "none" /\ login_state = "pending" /\ owner_active = TRUE /\ logout_req = FALSE /\ last_cb_matched = TRUE /\ turn_in_group = FALSE /\ login_in_group = TRUE /\ turn_env_tainted = FALSE /\ turn_rev = 0 /\ rwlock = 0 /\ profile_rev = 0`
