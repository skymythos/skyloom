package application

import (
	"context"
	"sync"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
)

const integrationOwner = "10000000-0000-4000-8000-000000000001"
const integrationWorkspace = "20000000-0000-4000-8000-000000000001"
const integrationMachine = "30000000-0000-4000-8000-000000000001"

type integrationBindings struct {
	mu     sync.Mutex
	values map[string]executionenvironment.Binding
}

func (s *integrationBindings) Get(_ context.Context, owner, kind, id string) (executionenvironment.Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[owner+"\x00"+kind+"\x00"+id]
	return v, ok, nil
}
func (s *integrationBindings) Bind(_ context.Context, owner, kind, id string, v executionenvironment.Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := owner + "\x00" + kind + "\x00" + id
	if old, ok := s.values[k]; ok && old != v {
		return executionenvironment.ErrConflict
	}
	s.values[k] = v
	return nil
}
