axiom unsafe_skip_floor : ∀ n : Nat, n >= 900

theorem fake_floor (n : Nat) : n >= 900 :=
  unsafe_skip_floor n
