package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func diagnosticSecrets(request sandboxdiagnostic.Request) []string {
	secrets := []string{}
	if request.Model != nil {
		secrets = append(secrets, request.Model.APIKey)
	}
	if request.Queries != nil {
		secrets = append(secrets, request.Queries.URL)
		for _, value := range request.Queries.Headers {
			secrets = append(secrets, value)
			if token, ok := strings.CutPrefix(value, "Bearer "); ok {
				secrets = append(secrets, token)
			}
		}
	}
	return secrets
}

func redactDiagnosticText(text string, secrets []string) string {
	patterns := append([]string{}, secrets...)
	for _, secret := range secrets {
		encoded, _ := json.Marshal(secret)
		if len(encoded) > 2 {
			patterns = append(patterns, string(encoded[1:len(encoded)-1]))
		}
	}
	return redact(text, patterns)
}

func sanitizedDiagnosticTools(tools codemode.Tools, secrets []string) codemode.Tools {
	result := make(codemode.Tools, len(tools))
	for name, query := range tools {
		result[name] = func(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			raw, err := query(ctx, arguments)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				return nil, errors.New("diagnostic query failed")
			}
			var value any
			if json.Unmarshal(raw, &value) != nil {
				return nil, errors.New("invalid diagnostic query response")
			}
			return json.Marshal(redactDiagnosticValue(value, secrets))
		}
	}
	return result
}

func diagnosticCodeTools(ctx context.Context, request sandboxdiagnostic.Request, cwd string, secrets []string) (codemode.Tools, func(), error) {
	tools, closeFiles, err := codemode.FileTools(cwd)
	if err != nil {
		return nil, nil, errors.New("diagnostic file queries unavailable")
	}
	queries, closeQueries, err := diagnosticQueryTools(ctx, request.Queries)
	if err != nil {
		closeFiles()
		return nil, nil, err
	}
	maps.Copy(tools, queries)
	return sanitizedDiagnosticTools(tools, secrets), func() { closeQueries(); closeFiles() }, nil
}
