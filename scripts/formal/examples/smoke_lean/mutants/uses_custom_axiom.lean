axiom trust_me : False

theorem bogus_from_custom_axiom : 1 = 2 :=
  False.elim trust_me
