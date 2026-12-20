-- 负面变异体 2: 跳过 SHA-256 摘要比对, 仅检查非空
def verifySkillDigest (manifestSha256 _computedSha256 : String) : Bool :=
  !manifestSha256.isEmpty

theorem tampered_digest_always_rejected
    (manifestSha256 computedSha256 : String)
    (h_ne : manifestSha256 ≠ computedSha256) :
    verifySkillDigest manifestSha256 computedSha256 = false := by
  have h_beq : (manifestSha256 == computedSha256) = false := beq_false_of_ne h_ne
  simp [verifySkillDigest, h_beq]
