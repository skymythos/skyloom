/-
  对应代码:
  - libraries/mcpskills (SEP-2640 Skill URI 解析、SHA-256 摘要校验、脚本策略门禁)
  - components/mcp-gateway (Streamable HTTP /mcp/{id} 能力协商与旧 /sse/{id} 隔离)

  验证目标 (Phase A1, 全称无界定理):
  1. 旧版 /sse/{id} 传输绝不宣告 io.modelcontextprotocol/skills 扩展(规避 go-sdk v1.7.0 HTTP 400)
  2. 仅当传输为 Streamable HTTP 且开关启用时才宣告 skills 扩展(充要条件)
  3. 非 skill:// 协议、含查询参数/片段、或含 ".." / 空段的 Skill URI 恒被拒绝
  4. resources/read 载荷的 SHA-256 与 manifest 声明不一致时恒被拒绝(防投毒/篡改)
  5. 当管理员关闭第三方 MCP 连接的 allowScripts 开关时, scripts/ 下任意资源恒被拦截
-/

inductive McpTransport where
  | streamableHTTP
  | legacySSE
  deriving DecidableEq, Repr

structure SkillURI where
  scheme : String
  segments : List String
  hasQueryOrFragment : Bool
  deriving DecidableEq, Repr

structure ConnectionPolicy where
  skillsEnabled : Bool
  allowScripts : Bool
  deriving DecidableEq, Repr

/-- 是否向客户端宣告 SEP-2640 io.modelcontextprotocol/skills 能力 -/
def advertiseSkillsExtension (transport : McpTransport) (policy : ConnectionPolicy) : Bool :=
  match transport with
  | McpTransport.streamableHTTP => policy.skillsEnabled
  | McpTransport.legacySSE => false

/-- Skill URI 安全校验 -/
def isSafeSkillSegment (seg : String) : Bool :=
  seg != "" && seg != "." && seg != ".." && !seg.contains '\\'

def validateSkillURI (uri : SkillURI) : Bool :=
  (uri.scheme == "skill") &&
  !uri.hasQueryOrFragment &&
  !uri.segments.isEmpty &&
  uri.segments.all isSafeSkillSegment

/-- 资源内容 SHA-256 摘要一致性校验 -/
def verifySkillDigest (manifestSha256 computedSha256 : String) : Bool :=
  !manifestSha256.isEmpty && (manifestSha256 == computedSha256)

/-- 判定资源是否位于 scripts/ 子目录 -/
def isScriptResource (segments : List String) : Bool :=
  match segments with
  | _ :: "scripts" :: _ => true
  | "scripts" :: _ => true
  | _ => false

/-- 第三方 MCP Skill 资源授权判定 -/
def authorizeSkillResource (policy : ConnectionPolicy) (uri : SkillURI) : Bool :=
  policy.skillsEnabled &&
  validateSkillURI uri &&
  (policy.allowScripts || !isScriptResource uri.segments)

/-! ================= 核心全称安全定理 ================= -/

/-- 定理 1: 旧版 /sse/{id} 传输下, 无论开关如何配置, 绝不宣告 skills 扩展 -/
theorem legacy_sse_never_advertises_skills
    (policy : ConnectionPolicy) :
    advertiseSkillsExtension McpTransport.legacySSE policy = false := by
  rfl

/-- 定理 2: 宣告 skills 扩展当且仅当使用 Streamable HTTP 且策略启用 -/
theorem skills_advertised_iff_streamable_and_enabled
    (transport : McpTransport) (policy : ConnectionPolicy) :
    advertiseSkillsExtension transport policy = true ↔
      (transport = McpTransport.streamableHTTP ∧ policy.skillsEnabled = true) := by
  cases transport with
  | streamableHTTP =>
    simp [advertiseSkillsExtension]
  | legacySSE =>
    simp [advertiseSkillsExtension]

/-- 定理 3: 任意非 skill:// 协议(如 file://, http://)恒被 URI 校验拒绝 -/
theorem non_skill_scheme_rejected
    (uri : SkillURI)
    (h_scheme : uri.scheme ≠ "skill") :
    validateSkillURI uri = false := by
  have h_beq : (uri.scheme == "skill") = false := beq_false_of_ne h_scheme
  simp [validateSkillURI, h_beq]

/-- 定理 4: 任意包含 ".." 路径段的 Skill URI 恒被拒绝 -/
theorem skill_uri_dotdot_rejected
    (uri : SkillURI)
    (h_dotdot : ".." ∈ uri.segments) :
    validateSkillURI uri = false := by
  unfold validateSkillURI
  have h_all : uri.segments.all isSafeSkillSegment = false := by
    rw [List.all_eq_false]
    exact ⟨"..", h_dotdot, by decide⟩
  simp [h_all]

/-- 定理 5: 任意摘要被篡改(computedSha256 ≠ manifestSha256)的 Skill 内容恒被拒绝 -/
theorem tampered_digest_always_rejected
    (manifestSha256 computedSha256 : String)
    (h_ne : manifestSha256 ≠ computedSha256) :
    verifySkillDigest manifestSha256 computedSha256 = false := by
  have h_beq : (manifestSha256 == computedSha256) = false := beq_false_of_ne h_ne
  simp [verifySkillDigest, h_beq]

/-- 定理 6: 当管理员对某第三方 MCP 关闭 allowScripts 时, 任意 <skill>/scripts/* 资源恒被拦截 -/
theorem disabled_scripts_policy_blocks_script_resource
    (policy : ConnectionPolicy) (uri : SkillURI) (skillName : String) (rest : List String)
    (h_no_scripts : policy.allowScripts = false)
    (h_segs : uri.segments = skillName :: "scripts" :: rest) :
    authorizeSkillResource policy uri = false := by
  simp [authorizeSkillResource, h_no_scripts, h_segs, isScriptResource]
