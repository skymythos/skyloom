package sandbox

import "testing"

func TestConfirmedAllocationUsesFrozenRequests(t *testing.T) {
	cpu, memory, err := ConfirmedAllocation(ResourceRequirements{
		Requests: map[string]string{"cpu": "500m", "memory": "512Mi"},
		Limits:   map[string]string{"cpu": "2000m", "memory": "2048Mi"},
	})
	if err != nil || cpu != 500 || memory != 512 {
		t.Fatalf("allocation = %d %d, %v", cpu, memory, err)
	}
	cpu, memory, err = ConfirmedAllocation(ResourceRequirements{Requests: map[string]string{"cpu": "2", "memory": "4Gi"}})
	if err != nil || cpu != 2000 || memory != 4096 {
		t.Fatalf("core allocation = %d %d, %v", cpu, memory, err)
	}
	cpu, memory, err = ConfirmedAllocation(ResourceRequirements{Requests: map[string]string{"cpu": "1.5", "memory": "1.5Gi"}})
	if err != nil || cpu != 1500 || memory != 1536 {
		t.Fatalf("fractional allocation = %d %d, %v", cpu, memory, err)
	}
	if _, _, err = ConfirmedAllocation(ResourceRequirements{Requests: map[string]string{"cpu": "2", "memory": "4G"}}); err == nil {
		t.Fatal("unknown memory suffix was accepted")
	}
	if _, _, err = ConfirmedAllocation(ResourceRequirements{Requests: map[string]string{"cpu": "", "memory": "4Gi"}}); err == nil {
		t.Fatal("empty cpu request was accepted")
	}
}
