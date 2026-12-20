namespace SkyBotScheduleBackendMutant

axiom fake_timeout_axiom : False

theorem broken_with_axiom : 1 = 2 := by
  exact False.elim fake_timeout_axiom

end SkyBotScheduleBackendMutant
