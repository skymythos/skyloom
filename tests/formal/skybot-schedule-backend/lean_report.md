# Lean 4 Formal Proof Report: ScheduleBackendAlgebra

## Primary Proof
- Result: **PASS**
- Theorems verified: `11`
- Forbidden axioms / `sorry`: `none`

## Negative Mutants (Fault-Injection Checks)

| Mutant | Caught | Reason |
| --- | --- | --- |
| `custom_axiom` | PASS | `declared_axiom:fake_timeout_axiom` |
| `uses_sorry` | PASS | `lean_exit_1` |
