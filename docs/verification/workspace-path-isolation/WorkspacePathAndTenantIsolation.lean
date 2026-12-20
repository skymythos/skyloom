/-
  对应代码:
  - libraries/workspacesync/keyspace.go (五层隔离 S3 键空间与租户内 CAS 去重)
  - libraries/workspacesync/pathguard.go (路径穿越拦截与凭据目录剥离)
  - components/control-plane/internal/environment/presign.go (单对象 Presigned URL 签发)

  验证目标 (Phase A3, 全称无界定理):
  1. 不同用户或不同工作区环境的 S3 对象键集合严格不相交(零越权覆盖/读取可能)
  2. 即使两个租户上传完全相同内容哈希 h, 其 CAS 块对象键依然严格不相交(彻底消除跨租户去重侧信道)
  3. 签发给沙盒/浏览器的 Presigned URL 仅授予单对象 Get/Put, 永不包含 ListBucket 权限
  4. 任意包含 ".." 或空前缀(绝对路径)的路径段恒被路径守卫拒绝(防目录穿越)
  5. 任意位于 .fusion/skybot-subscriptions 或 .ssh 下的个人敏感凭据路径绝不进入可回滚快照
-/

structure TenantScope where
  userId : String
  envId : String
  deriving DecidableEq, Repr

structure S3ObjectKey where
  userId : String
  envId : String
  category : String
  itemKey : String
  deriving DecidableEq, Repr

inductive S3Perm where
  | getObject
  | putObject
  | listBucket
  deriving DecidableEq, Repr

structure PresignedGrant where
  key : S3ObjectKey
  perm : S3Perm
  deriving DecidableEq, Repr

/-- 工作区对象键构造: 强制绑定 (userId, envId) 前缀 -/
def workspaceObjectKey (scope : TenantScope) (category item : String) : S3ObjectKey :=
  { userId := scope.userId, envId := scope.envId, category := category, itemKey := item }

/-- 内容寻址块(CAS)对象键构造: 严禁全局共享哈希桶, 强制隔离在 (userId, envId) 下 -/
def casObjectKey (scope : TenantScope) (sha256 : String) : S3ObjectKey :=
  workspaceObjectKey scope "cas" sha256

/-- 签发单对象 Presigned URL(只允许读写单对象, 绝不签发 ListBucket) -/
def mintPresignedGrant (scope : TenantScope) (category item : String) (isWrite : Bool) : PresignedGrant :=
  { key := workspaceObjectKey scope category item
  , perm := if isWrite then S3Perm.putObject else S3Perm.getObject }

/-- 相对路径安全校验: 禁止空路径、禁止空段(对应前导/双斜杠)、禁止 "." 与 ".." -/
def isSafeSegment (seg : String) : Bool :=
  seg != "" && seg != "." && seg != ".."

def validateRelativePath (segments : List String) : Bool :=
  !segments.isEmpty && segments.all isSafeSegment

/-- 敏感凭据目录判定: .ssh 与 .fusion/skybot-subscriptions 走独立 SecretStore, 不进可回滚快照 -/
def isCredentialPath (segments : List String) : Bool :=
  match segments with
  | ".ssh" :: _ => true
  | ".fusion" :: "skybot-subscriptions" :: _ => true
  | _ => false

/-- 是否允许写入可回滚 S3 工作区快照 -/
def includeInRollbackSnapshot (segments : List String) : Bool :=
  validateRelativePath segments && !isCredentialPath segments

/-! ================= 核心全称安全定理 ================= -/

/-- 定理 1: 只要 (userId, envId) 不同, 构造出的任意工作区对象键必严格不相交 -/
theorem workspace_keys_disjoint_across_tenants
    (s1 s2 : TenantScope) (c1 c2 i1 i2 : String)
    (h_ne : s1 ≠ s2) :
    workspaceObjectKey s1 c1 i1 ≠ workspaceObjectKey s2 c2 i2 := by
  intro h_eq
  cases s1 with
  | mk u1 e1 =>
    cases s2 with
    | mk u2 e2 =>
      simp [workspaceObjectKey] at h_eq
      exact h_ne (by rw [h_eq.1, h_eq.2.1])

/-- 定理 2: 即使两租户上传完全相同哈希 sha256, 租户内 CAS 对象键仍严格隔离(零跨租户去重侧信道) -/
theorem no_cross_tenant_cas_dedup
    (s1 s2 : TenantScope) (sha256 : String)
    (h_ne : s1 ≠ s2) :
    casObjectKey s1 sha256 ≠ casObjectKey s2 sha256 := by
  exact workspace_keys_disjoint_across_tenants s1 s2 "cas" "cas" sha256 sha256 h_ne

/-- 定理 3: 签发给沙盒/浏览器的任意 Presigned URL 永不包含 ListBucket 权限 -/
theorem presigned_grant_never_lists_bucket
    (scope : TenantScope) (category item : String) (isWrite : Bool) :
    (mintPresignedGrant scope category item isWrite).perm ≠ S3Perm.listBucket := by
  cases isWrite <;> simp [mintPresignedGrant]

/-- 定理 4: 任意包含 ".." 的路径段恒被 validateRelativePath 拒绝(防目录穿越) -/
theorem dotdot_traversal_always_rejected
    (segments : List String)
    (h_has_dotdot : ".." ∈ segments) :
    validateRelativePath segments = false := by
  unfold validateRelativePath
  cases h_empty : segments.isEmpty with
  | true => simp
  | false =>
    simp
    exact ⟨"..", h_has_dotdot, by decide⟩

/-- 定理 5: 任意空段(前导绝对路径 "/" 或双斜杠)恒被 validateRelativePath 拒绝 -/
theorem empty_segment_always_rejected
    (segments : List String)
    (h_has_empty : "" ∈ segments) :
    validateRelativePath segments = false := by
  unfold validateRelativePath
  cases h_empty : segments.isEmpty with
  | true => simp
  | false =>
    simp
    exact ⟨"", h_has_empty, by decide⟩

/-- 定理 6: .ssh 下任意文件绝不进入可回滚工作区快照 -/
theorem ssh_dir_excluded_from_rollback_snapshot
    (rest : List String) :
    includeInRollbackSnapshot (".ssh" :: rest) = false := by
  simp [includeInRollbackSnapshot, isCredentialPath]

/-- 定理 7: .fusion/skybot-subscriptions 下任意文件绝不进入可回滚工作区快照 -/
theorem subscriptions_dir_excluded_from_rollback_snapshot
    (rest : List String) :
    includeInRollbackSnapshot (".fusion" :: "skybot-subscriptions" :: rest) = false := by
  simp [includeInRollbackSnapshot, isCredentialPath]
