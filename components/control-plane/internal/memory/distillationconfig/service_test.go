package distillationconfig

import (
	"context"
)

type configStore struct {
	config Configuration
}

func (r *configStore) Load(context.Context) (Configuration, error) { return r.config, nil }
func (r *configStore) Save(_ context.Context, v Configuration, expected uint64) (Configuration, error) {
	if expected != r.config.Revision {
		return Configuration{}, ErrRevisionConflict
	}
	r.config = v
	return v, nil
}
