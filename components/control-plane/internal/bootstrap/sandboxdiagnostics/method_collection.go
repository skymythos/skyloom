package sandboxdiagnostics

import (
	"encoding/json"
	"reflect"
	"slices"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func ValidateCollectedMethod(request sandboxdiagnostic.Request, artifact sandboxdiagnostic.ExecutionArtifact) error {
	var record codemode.Record
	var identity MethodIdentity
	if json.Unmarshal(artifact.Body, &record) != nil || json.Unmarshal([]byte(record.Identity), &identity) != nil {
		return workspaceagent.ErrInvalid
	}
	if identity.MethodID == "" {
		if identity.MethodRevision != "" || identity.MethodSourceDigest != "" {
			return workspaceagent.ErrForbidden
		}
		return nil
	}
	for _, method := range request.Methods {
		if method.ID != identity.MethodID {
			continue
		}
		if !collectedDiagnosticMethodMatches(method, identity, record.Request.Code) {
			return workspaceagent.ErrForbidden
		}
		return nil
	}
	return workspaceagent.ErrForbidden
}

func collectedDiagnosticMethodMatches(method sandboxdiagnostic.ExecutableScript, identity MethodIdentity, code string) bool {
	return method.Revision == identity.MethodRevision && method.SourceDigest == identity.MethodSourceDigest && method.Code == code && slices.Equal(method.RequiredTools, identity.RequiredTools) && diagnosticSchemaEqual(method.InputSchema, identity.InputSchema)
}

func diagnosticSchemaEqual(left, right json.RawMessage) bool {
	var a, b any
	return json.Unmarshal(left, &a) == nil && json.Unmarshal(right, &b) == nil && reflect.DeepEqual(a, b)
}
