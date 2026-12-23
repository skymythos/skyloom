---------------------------- MODULE LeaseLock ----------------------------
EXTENDS Naturals, FiniteSets

CONSTANTS Mutation

VARIABLES owner, active

vars == <<owner, active>>

Owners == {"none", "r1", "r2"}

TypeOK ==
    /\ owner \in Owners
    /\ active \subseteq {"r1", "r2"}

Init ==
    /\ owner = "none"
    /\ active = {}

Acquire(r) ==
    /\ r \in {"r1", "r2"}
    /\ (owner = "none" \/ Mutation = "double_acquire")
    /\ owner' = r
    /\ active' = active \cup {r}

Release(r) ==
    /\ r \in active
    /\ active' = active \ {r}
    /\ owner' = IF active' = {} THEN "none" ELSE owner

Next ==
    \/ \E r \in {"r1", "r2"} : Acquire(r)
    \/ \E r \in {"r1", "r2"} : Release(r)

Spec ==
    /\ Init
    /\ [][Next]_vars
    /\ \A r \in {"r1", "r2"} : WF_vars(Release(r))

NoDoubleOwner ==
    Cardinality(active) <= 1

LeaseEventuallyReleased ==
    (active /= {}) ~> (active = {})

\* 使用有限集合展开避免额外引入 FiniteSets 以外的复杂度
=============================================================================
