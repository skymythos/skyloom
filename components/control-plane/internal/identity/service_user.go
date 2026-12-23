package identity

import "fmt"

// ErrServiceUserManagedByAgentCowork is returned by the ordinary member and platform-user
// mutators when the target is a service user. Service users belonged to the
// retired Agent Cowork assistant: the existing rows stay, deactivated, and no
// member or platform operation may change their role, status or lifecycle.
var ErrServiceUserManagedByAgentCowork = fmt.Errorf("%w: target is a service user; service users are read-only", ErrInvalid)
