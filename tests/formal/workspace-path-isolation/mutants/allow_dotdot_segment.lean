-- 负面变异体 2: 路径校验遗漏 ".." 检查
def isSafeSegment (seg : String) : Bool :=
  seg != "" && seg != "."

def validateRelativePath (segments : List String) : Bool :=
  !segments.isEmpty && segments.all isSafeSegment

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
