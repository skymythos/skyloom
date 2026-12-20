----------------------- MODULE AGYSubscriptionCompliance -----------------------
EXTENDS Integers

CONSTANTS Mutation

VARIABLES
    topology,
    owner_active,
    login_state,
    profile_rev,
    rwlock,
    turn_runtime,
    turn_rev,
    turn_env_tainted,
    turn_in_group,
    login_in_group,
    logout_req,
    last_cb_matched

vars == <<
    topology, owner_active, login_state, profile_rev, rwlock,
    turn_runtime, turn_rev, turn_env_tainted, turn_in_group,
    login_in_group, logout_req, last_cb_matched
>>

Topologies == {"saas", "private"}
LoginStates == {"signed_out", "pending", "connected"}
Runtimes == {"none", "agy", "pi"}

TopologyAllowsAGY ==
    topology = "private" \/ Mutation = "allow_saas_agy"

TypeOK ==
    /\ topology \in Topologies
    /\ owner_active \in BOOLEAN
    /\ login_state \in LoginStates
    /\ profile_rev \in 0..2
    /\ rwlock \in {-1, 0, 1}
    /\ turn_runtime \in Runtimes
    /\ turn_rev \in 0..2
    /\ turn_env_tainted \in BOOLEAN
    /\ turn_in_group \in BOOLEAN
    /\ login_in_group \in BOOLEAN
    /\ logout_req \in BOOLEAN
    /\ last_cb_matched \in BOOLEAN

Init ==
    /\ topology \in Topologies
    /\ owner_active = TRUE
    /\ login_state = "signed_out"
    /\ profile_rev = 0
    /\ rwlock = 0
    /\ turn_runtime = "none"
    /\ turn_rev = 0
    /\ turn_env_tainted = FALSE
    /\ turn_in_group = FALSE
    /\ login_in_group = FALSE
    /\ logout_req = FALSE
    /\ last_cb_matched = TRUE

\* 对应 skybot_subscriptions.go:Start & sandboxsubscription/agy_login.go:Start
StartLogin(isGroup) ==
    /\ login_state = "signed_out"
    /\ rwlock = 0
    /\ profile_rev < 2
    /\ TopologyAllowsAGY
    /\ owner_active
    /\ (~isGroup \/ Mutation = "skip_group_guard")
    /\ login_state' = "pending"
    /\ login_in_group' = isGroup
    /\ UNCHANGED <<topology, owner_active, profile_rev, rwlock, turn_runtime, turn_rev, turn_env_tainted, turn_in_group, logout_req, last_cb_matched>>

\* 对应 sandboxsubscription/agy_login.go:Complete（常量时间 state 校验）
CompleteLogin(cbMatched) ==
    /\ login_state = "pending"
    /\ rwlock = 0
    /\ (cbMatched \/ Mutation = "skip_callback_state_check")
    /\ login_state' = "connected"
    /\ profile_rev' = profile_rev + 1
    /\ last_cb_matched' = cbMatched
    /\ UNCHANGED <<topology, owner_active, rwlock, turn_runtime, turn_rev, turn_env_tainted, turn_in_group, login_in_group, logout_req>>

\* 对应 sandboxsubscription/agy_login.go:Cancel 或超时终止
CancelLogin ==
    /\ login_state = "pending"
    /\ login_state' = "signed_out"
    /\ login_in_group' = FALSE
    /\ UNCHANGED <<topology, owner_active, profile_rev, rwlock, turn_runtime, turn_rev, turn_env_tainted, turn_in_group, logout_req, last_cb_matched>>

\* 对应 sandbox_subscription.go:authorizeSandboxSubscription & bootstrap/development/subscriptions.go:environment
StartTurn(rt, isGroup, envTainted, reqRev) ==
    /\ rt \in {"agy", "pi"}
    /\ isGroup \in BOOLEAN
    /\ envTainted \in BOOLEAN
    /\ reqRev \in 0..2
    /\ login_state = "connected"
    /\ ~logout_req
    /\ rwlock = 0
    /\ TopologyAllowsAGY
    /\ owner_active
    /\ (~isGroup \/ Mutation = "skip_group_guard")
    /\ (rt = "agy" \/ Mutation = "fallback_to_pi")
    /\ (~envTainted \/ Mutation = "inherit_gemini_api_key")
    /\ (reqRev = profile_rev \/ Mutation = "reuse_stale_revision")
    /\ rwlock' = 1
    /\ turn_runtime' = rt
    /\ turn_rev' = reqRev
    /\ turn_env_tainted' = envTainted
    /\ turn_in_group' = isGroup
    /\ UNCHANGED <<topology, owner_active, login_state, profile_rev, login_in_group, logout_req, last_cb_matched>>

FinishTurn ==
    /\ rwlock = 1
    /\ rwlock' = 0
    /\ turn_runtime' = "none"
    /\ turn_rev' = 0
    /\ turn_env_tainted' = FALSE
    /\ turn_in_group' = FALSE
    /\ UNCHANGED <<topology, owner_active, login_state, profile_rev, login_in_group, logout_req, last_cb_matched>>

RequestLogout ==
    /\ login_state = "connected"
    /\ ~logout_req
    /\ logout_req' = TRUE
    /\ UNCHANGED <<topology, owner_active, login_state, profile_rev, rwlock, turn_runtime, turn_rev, turn_env_tainted, turn_in_group, login_in_group, last_cb_matched>>

\* 对应 bootstrap/development/subscriptions.go:ServeHTTP profileMu.TryLock() 互斥登出
ExecuteLogout ==
    /\ logout_req
    /\ (rwlock = 0 \/ Mutation = "concurrent_logout_during_turn")
    /\ login_state' = "signed_out"
    /\ login_in_group' = FALSE
    /\ logout_req' = FALSE
    /\ UNCHANGED <<topology, owner_active, profile_rev, rwlock, turn_runtime, turn_rev, turn_env_tainted, turn_in_group, last_cb_matched>>

RevokeOwner ==
    /\ owner_active
    /\ rwlock = 0
    /\ login_state /= "pending"
    /\ owner_active' = FALSE
    /\ UNCHANGED <<topology, login_state, profile_rev, rwlock, turn_runtime, turn_rev, turn_env_tainted, turn_in_group, login_in_group, logout_req, last_cb_matched>>

Idle ==
    UNCHANGED vars

Next ==
    \/ \E g \in BOOLEAN : StartLogin(g)
    \/ \E m \in BOOLEAN : CompleteLogin(m)
    \/ CancelLogin
    \/ \E rt \in {"agy", "pi"}, g \in BOOLEAN, e \in BOOLEAN, r \in 0..2 : StartTurn(rt, g, e, r)
    \/ FinishTurn
    \/ RequestLogout
    \/ ExecuteLogout
    \/ RevokeOwner
    \/ Idle

Spec ==
    /\ Init
    /\ [][Next]_vars
    /\ WF_vars(CancelLogin)
    /\ WF_vars(FinishTurn)
    /\ WF_vars(ExecuteLogout)

\* --- Safety Invariants ---

NoSaaSConsumerAGY ==
    topology = "saas" => (login_state = "signed_out" /\ rwlock = 0)

StrictAGYRuntimeOnly ==
    rwlock = 1 => turn_runtime = "agy"

SingleOwnerNonGroupOnly ==
    /\ ~login_in_group
    /\ ~turn_in_group

OAuthCallbackStateMatch ==
    login_state = "connected" => last_cb_matched

ProfileLockAndRevisionIsolation ==
    /\ (rwlock = 1 => login_state = "connected")
    /\ (rwlock = 1 => turn_rev = profile_rev)

NoTaintedEnvLaunch ==
    rwlock = 1 => ~turn_env_tainted

\* --- Temporal Liveness Properties ---

PendingEventuallyResolves ==
    (login_state = "pending") ~> (login_state \in {"connected", "signed_out"})

LogoutEventuallyDrains ==
    logout_req ~> (login_state = "signed_out" /\ rwlock = 0 /\ ~logout_req)

================================================================================
