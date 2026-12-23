package sandboxdiagnostic

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	MaxExecutableScripts      = 8
	MaxExecutableScriptBytes  = 16 << 10
	MaxExecutableMethodsBytes = 256 << 10
)

var executableToolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

func validateExecutableScripts(methods []ExecutableScript) error {
	if len(methods) > MaxExecutableScripts {
		return errors.New("too many diagnostic methods")
	}
	seen := make(map[string]bool, len(methods))
	for _, method := range methods {
		if seen[method.ID] {
			return errors.New("duplicate diagnostic method")
		}
		seen[method.ID] = true
		if err := validateExecutableScript(method); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(methods)
	if err != nil || len(encoded) > MaxExecutableMethodsBytes {
		return errors.New("diagnostic methods exceed byte budget")
	}
	return nil
}

func validateExecutableScript(method ExecutableScript) error {
	if validateIdentifiers([]string{method.ID, method.Revision}) != nil || strings.TrimSpace(method.ID) != method.ID || strings.TrimSpace(method.Revision) != method.Revision {
		return errors.New("invalid diagnostic method identity")
	}
	if err := validateExecutableSource(method); err != nil {
		return err
	}
	if !validExecutableSchema(method.InputSchema) {
		return errors.New("invalid diagnostic method input schema")
	}
	return validateExecutableTools(method.RequiredTools)
}

func validateExecutableSource(method ExecutableScript) error {
	if strings.TrimSpace(method.Code) == "" || len(method.Code) > MaxExecutableScriptBytes || !utf8.ValidString(method.Code) ||
		len(method.Description) > 2<<10 || !utf8.ValidString(method.Description) {
		return errors.New("invalid diagnostic method source or description")
	}
	digest := sha256.Sum256([]byte(method.Code))
	if method.SourceDigest != hex.EncodeToString(digest[:]) {
		return errors.New("diagnostic method source digest mismatch")
	}
	return nil
}

func validExecutableSchema(raw json.RawMessage) bool {
	var schema map[string]json.RawMessage
	return len(raw) > 0 && len(raw) <= 16<<10 && utf8.Valid(raw) && json.Unmarshal(raw, &schema) == nil && schema != nil
}

func validateExecutableTools(tools []string) error {
	if len(tools) > 32 {
		return errors.New("too many diagnostic method tools")
	}
	seen := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if !executableToolName.MatchString(tool) || seen[tool] || slices.Contains([]string{"then", "constructor", "prototype", "__proto__"}, tool) {
			return errors.New("invalid diagnostic method tool")
		}
		seen[tool] = true
	}
	return nil
}

func cloneExecutableScripts(methods []ExecutableScript) []ExecutableScript {
	cloned := slices.Clone(methods)
	for i := range cloned {
		cloned[i].InputSchema = bytes.Clone(cloned[i].InputSchema)
		cloned[i].RequiredTools = slices.Clone(cloned[i].RequiredTools)
	}
	return cloned
}
