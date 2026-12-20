package toolchain

var (
	OrderedKinds      = orderedKinds
	MatchesVersion    = matchesVersion
	ServiceRepository = func(svc *Service) Repository { return svc.repository }
)
