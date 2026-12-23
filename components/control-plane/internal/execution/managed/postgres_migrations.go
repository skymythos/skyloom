package managed

import (
	"context"
	"embed"
	"io/fs"
	"path"
	"sort"
)

//go:embed migrations/*.sql
var managedMigrationsFS embed.FS

// Migrate creates managed execution tables, columns, and indexes if absent.
func (s *PostgresStore) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(managedMigrationsFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		raw, readErr := fs.ReadFile(managedMigrationsFS, path.Join("migrations", entry.Name()))
		if readErr != nil {
			return readErr
		}
		if _, execErr := s.query.Exec(ctx, string(raw)); execErr != nil {
			return execErr
		}
	}
	return nil
}
