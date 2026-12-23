package skillworkspace

import (
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TestStoringRepository = storingRepository

var (
	BundleFiles    = bundleFiles
	CanDeleteDraft = canDeleteDraft
)

func SetServiceNow(s *Service, now func() time.Time)              { s.now = now }
func SetServiceRegistry(s *Service, r capabilityregistry.Service) { s.registry = r }
func ServiceRepository(s *Service) Repository                     { return s.repository }
func PostgresPool(r *PostgresRepository) *pgxpool.Pool            { return r.pool }
