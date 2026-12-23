package skillsync

import (
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
)

var (
	CapabilityIDFor       = capabilityIDFor
	AssignCredentialOwner = assignCredentialOwner
	ValidatePublication   = validatePublication
	RedactSyncError       = redactSyncError
)

func ValidateCredential(s Source) error { return s.validateCredential() }

func SourceSelects(s Source, path string) bool { return s.selects(path) }

func SetCoordinatorTestClock(c *Coordinator, now func() time.Time, newID func(string) string) {
	c.now = now
	c.newID = newID
}

func SetPublisherRegistry(p *RegistryPublisher, r registry.Service) { p.registry = r }
