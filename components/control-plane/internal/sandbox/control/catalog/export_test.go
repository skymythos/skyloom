package sandboxcatalog

import "context"

var BuiltinEndpoint = builtinEndpoint

func AllocationFactsCPU(ctx context.Context, s *Service) (map[string]int64, bool) {
	totals, known, _ := s.allocationFacts(ctx)
	out := make(map[string]int64, len(totals))
	for k, v := range totals {
		out[k] = v.cpu
	}
	return out, known
}
