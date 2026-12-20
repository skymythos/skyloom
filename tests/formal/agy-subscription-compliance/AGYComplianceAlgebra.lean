-- AGY 个人订阅准入与路由合规代数（无界证明，无 sorry / 无自定义公理）。

inductive Topology where
  | multiTenantSaaS
  | privateSingleTenant
  | enterpriseBYOC
  deriving DecidableEq, Repr

inductive RuntimeID where
  | agy
  | claude
  | codex
  | pi
  deriving DecidableEq, Repr

inductive AdmissionOutcome where
  | admitNativeAGY
  | reject (code : String)
  deriving DecidableEq, Repr

def topologyAllowsConsumerAGY : Topology → Bool
  | Topology.multiTenantSaaS => false
  | Topology.privateSingleTenant => true
  | Topology.enterpriseBYOC => true

def admitConsumerAGY
    (topo : Topology)
    (rt : RuntimeID)
    (ownerActive isGroup envTainted : Bool) : AdmissionOutcome :=
  if !topologyAllowsConsumerAGY topo then
    AdmissionOutcome.reject "saas_topology_forbidden"
  else if !ownerActive then
    AdmissionOutcome.reject "owner_inactive"
  else if isGroup then
    AdmissionOutcome.reject "group_chat_forbidden"
  else if envTainted then
    AdmissionOutcome.reject "tainted_env"
  else if rt != RuntimeID.agy then
    AdmissionOutcome.reject "runtime_must_be_agy"
  else
    AdmissionOutcome.admitNativeAGY

theorem saas_forbids_consumer_agy (rt : RuntimeID) (ownerActive isGroup envTainted : Bool) :
    admitConsumerAGY Topology.multiTenantSaaS rt ownerActive isGroup envTainted =
      AdmissionOutcome.reject "saas_topology_forbidden" := by
  rfl

theorem group_chat_never_admitted (topo : Topology) (rt : RuntimeID) (ownerActive envTainted : Bool) :
    admitConsumerAGY topo rt ownerActive true envTainted ≠ AdmissionOutcome.admitNativeAGY := by
  cases topo <;> cases rt <;> cases ownerActive <;> cases envTainted <;> decide

theorem tainted_env_never_admitted (topo : Topology) (rt : RuntimeID) (ownerActive isGroup : Bool) :
    admitConsumerAGY topo rt ownerActive isGroup true ≠ AdmissionOutcome.admitNativeAGY := by
  cases topo <;> cases rt <;> cases ownerActive <;> cases isGroup <;> decide

theorem admitted_implies_strict_agy_runtime
    (topo : Topology) (rt : RuntimeID) (ownerActive isGroup envTainted : Bool)
    (h : admitConsumerAGY topo rt ownerActive isGroup envTainted = AdmissionOutcome.admitNativeAGY) :
    rt = RuntimeID.agy ∧ topologyAllowsConsumerAGY topo = true ∧
      ownerActive = true ∧ isGroup = false ∧ envTainted = false := by
  cases topo <;> cases rt <;> cases ownerActive <;> cases isGroup <;> cases envTainted <;>
    simp [admitConsumerAGY, topologyAllowsConsumerAGY] at h ⊢
