package sandboxcatalog

import "context"

func reservationKey(instanceID, identity string) string {
	return instanceID + "\x00" + identity
}

func (r *PostgresRepository) CompareAndSwapReservation(ctx context.Context, value ResourceReservation, expected uint64) (bool, error) {
	if !validID(value.ProviderInstanceID) || value.Identity == "" || value.CPUMillis < 0 || value.MemoryMiB < 0 {
		return false, ErrInvalid
	}
	query := "INSERT INTO sandbox_resource_reservations(provider_instance_id,identity,cpu_millis,memory_mib,released,updated_at) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (provider_instance_id,identity) DO NOTHING"
	args := []any{value.ProviderInstanceID, value.Identity, value.CPUMillis, value.MemoryMiB, value.Released, value.UpdatedAt}
	if expected > 0 {
		query = "UPDATE sandbox_resource_reservations SET cpu_millis=$3,memory_mib=$4,released=$5,updated_at=$6,revision=revision+1 WHERE provider_instance_id=$1 AND identity=$2 AND revision=$7"
		args = append(args, expected)
	}
	tag, err := r.query.Exec(ctx, query, args...)
	return tag.RowsAffected() == 1, err
}

func (s *Service) repairReservations(ctx context.Context, rows []ResourceReservation, active []ActiveAllocation) (map[string]bool, bool) {
	current := make(map[string]ResourceReservation, len(rows))
	for _, row := range rows {
		current[reservationKey(row.ProviderInstanceID, row.Identity)] = row
	}
	incomplete := map[string]bool{}
	changed := false
	for _, item := range active {
		if item.CPUMillis < 0 || item.MemoryMiB < 0 {
			incomplete[item.ProviderInstanceID] = true
			continue
		}
		row := current[reservationKey(item.ProviderInstanceID, item.Identity)]
		if reservationMatches(row, item) {
			continue
		}
		value := ResourceReservation{ProviderInstanceID: item.ProviderInstanceID, Identity: item.Identity, CPUMillis: item.CPUMillis, MemoryMiB: item.MemoryMiB, UpdatedAt: s.now().UTC()}
		applied, err := s.repository.CompareAndSwapReservation(ctx, value, row.Revision)
		if err != nil || !applied {
			incomplete[item.ProviderInstanceID] = true
		}
		// CAS 冲突也需重读，避免用修复前的账本报告容量。
		changed = true
	}
	return incomplete, changed
}

func reservationMatches(row ResourceReservation, item ActiveAllocation) bool {
	return row.Revision > 0 && !row.Released && row.CPUMillis == item.CPUMillis && row.MemoryMiB == item.MemoryMiB
}
