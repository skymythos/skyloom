-- 负面变异体 1: 错误启用跨租户全局 CAS 去重(去掉 userId/envId 隔离前缀)
structure TenantScope where
  userId : String
  envId : String
  deriving DecidableEq, Repr

structure S3ObjectKey where
  category : String
  itemKey : String
  deriving DecidableEq, Repr

def casObjectKey (_scope : TenantScope) (sha256 : String) : S3ObjectKey :=
  { category := "global-cas", itemKey := sha256 }

theorem no_cross_tenant_cas_dedup
    (s1 s2 : TenantScope) (sha256 : String)
    (h_ne : s1 ≠ s2) :
    casObjectKey s1 sha256 ≠ casObjectKey s2 sha256 := by
  intro h_eq
  exact h_ne (by cases h_eq; rfl)
