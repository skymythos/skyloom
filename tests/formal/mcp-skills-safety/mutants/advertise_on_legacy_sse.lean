-- 负面变异体 1: 在旧版 legacySSE 传输上错误宣告 skills 扩展
inductive McpTransport where
  | streamableHTTP
  | legacySSE
  deriving DecidableEq, Repr

structure ConnectionPolicy where
  skillsEnabled : Bool
  allowScripts : Bool
  deriving DecidableEq, Repr

def advertiseSkillsExtension (_transport : McpTransport) (policy : ConnectionPolicy) : Bool :=
  policy.skillsEnabled

theorem legacy_sse_never_advertises_skills
    (policy : ConnectionPolicy) :
    advertiseSkillsExtension McpTransport.legacySSE policy = false := by
  rfl
