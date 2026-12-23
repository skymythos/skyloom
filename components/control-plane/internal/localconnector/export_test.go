package localconnector

import "time"

const PairingTTL = pairingTTL

var HashSecret = hashSecret

func SetServiceNow(s *Service, now func() time.Time) { s.now = now }

func SetServiceJobTimings(s *Service, leaseTTL, pollInterval, rpcTimeout time.Duration) {
	s.jobLeaseTTL = leaseTTL
	s.jobPollInterval = pollInterval
	s.jobRPCTimeout = rpcTimeout
}

func ServiceRepo(s *Service) Repository { return s.repo }

func ServiceHub(s *Service) *Hub { return s.hub }
