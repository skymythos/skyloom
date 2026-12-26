package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/larksuite/cli/shortcuts"
	"github.com/larksuite/cli/shortcuts/common"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	ToolConnectionsList = "lark_connections_list"
	ToolSkillRead       = "lark_skill_read"
	ToolAPISchema       = "lark_api_schema"
	ToolAPICall         = "lark_api_call"
	DefaultRuntimeCap   = 100
)

type FlagSpec struct {
	JSONName string
	CLIFlag  string
	Type     string
	JSONBody bool
}

type CompiledShortcut struct {
	ToolName      string
	Service       string
	Command       string
	Description   string
	Risk          string
	ReadOnly      bool
	Destructive   bool
	SupportsUser  bool
	SupportsBot   bool
	UserScopes    []string
	BotScopes     []string
	Flags         map[string]FlagSpec
	Tool          *mcp.Tool
	PriorityScore int
}

type Registry struct {
	shortcuts []CompiledShortcut
	byName    map[string]CompiledShortcut
	metaTools []*mcp.Tool
}

var excludedServices = map[string]bool{
	"apps":       true,
	"auth":       true,
	"config":     true,
	"profile":    true,
	"doctor":     true,
	"update":     true,
	"completion": true,
	"events":     true,
	"whoami":     true,
	"skills":     true,
}

var strippedFlags = map[string]bool{
	"format":       true,
	"json":         true,
	"pretty":       true,
	"quiet":        true,
	"api-version":  true,
	"as":           true,
	"profile":      true,
	"dry-run":      true,
	"help":         true,
	"print-schema": true,
	"flag-name":    true,
}

func Compile() (*Registry, error) {
	rawShortcuts := shortcuts.AllShortcuts()
	reg := &Registry{
		shortcuts: make([]CompiledShortcut, 0, len(rawShortcuts)),
		byName:    make(map[string]CompiledShortcut, len(rawShortcuts)),
		metaTools: buildMetaTools(),
	}
	seenNames := make(map[string]bool, len(rawShortcuts))
	for _, meta := range reg.metaTools {
		seenNames[meta.Name] = true
	}
	for _, sc := range rawShortcuts {
		if !eligibleShortcut(sc) {
			continue
		}
		name := canonicalToolName(sc.Service, sc.Command)
		if seenNames[name] {
			continue
		}
		seenNames[name] = true
		compiled, err := compileShortcut(name, sc)
		if err != nil {
			return nil, err
		}
		reg.shortcuts = append(reg.shortcuts, compiled)
		reg.byName[compiled.ToolName] = compiled
	}
	slices.SortFunc(reg.shortcuts, func(a, b CompiledShortcut) int {
		if a.PriorityScore != b.PriorityScore {
			return b.PriorityScore - a.PriorityScore
		}
		return strings.Compare(a.ToolName, b.ToolName)
	})
	return reg, nil
}

func eligibleShortcut(sc common.Shortcut) bool {
	if excludedServices[sc.Service] || sc.Hidden {
		return false
	}
	supportsUser, supportsBot := shortcutIdentitySupport(sc)
	if !supportsUser && !supportsBot {
		return false
	}
	return strings.TrimSpace(sc.Service) != "" && strings.TrimSpace(sc.Command) != ""
}

func shortcutIdentitySupport(sc common.Shortcut) (supportsUser, supportsBot bool) {
	if len(sc.AuthTypes) == 0 {
		return true, false
	}
	return slices.Contains(sc.AuthTypes, "user"), slices.Contains(sc.AuthTypes, "bot")
}

func canonicalToolName(service, command string) string {
	verb := strings.TrimPrefix(strings.TrimSpace(command), "+")
	verb = strings.NewReplacer("-", "_", ".", "_", "/", "_", " ", "_").Replace(verb)
	svc := strings.NewReplacer("-", "_", ".", "_").Replace(strings.TrimSpace(service))
	base := "lark_" + svc + "_" + verb
	if len(base) <= 64 {
		return base
	}
	sum := sha256.Sum256([]byte(base))
	suffix := "_" + hex.EncodeToString(sum[:4])
	return base[:64-len(suffix)] + suffix
}

type dynamicValue = any
type dynamicObject = map[string]dynamicValue

func compileShortcut(name string, sc common.Shortcut) (CompiledShortcut, error) {
	props := dynamicObject{
		"connection_id": dynamicObject{
			"type":        "string",
			"description": "Optional Lark/Feishu connection ID when multiple accounts are authorized",
		},
	}
	required := make([]string, 0)
	flags := make(map[string]FlagSpec, len(sc.Flags))
	for _, f := range sc.Flags {
		if f.Hidden || strippedFlags[f.Name] {
			continue
		}
		jsonName := strings.NewReplacer("-", "_", ".", "_").Replace(f.Name)
		if jsonName == "" || jsonName == "connection_id" {
			continue
		}
		propSchema, isJSONBody := compileFlagSchema(sc, f)
		props[jsonName] = propSchema
		flags[jsonName] = FlagSpec{
			JSONName: jsonName,
			CLIFlag:  f.Name,
			Type:     f.Type,
			JSONBody: isJSONBody,
		}
		if f.Required && !slices.Contains(required, jsonName) {
			required = append(required, jsonName)
		}
	}
	slices.Sort(required)
	schemaObj := dynamicObject{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schemaObj["required"] = required
	}
	return buildCompiledShortcut(name, sc, schemaObj, flags)
}

func buildCompiledShortcut(name string, sc common.Shortcut, schemaObj dynamicObject, flags map[string]FlagSpec) (CompiledShortcut, error) {
	rawSchema, err := json.Marshal(schemaObj)
	if err != nil {
		return CompiledShortcut{}, err
	}
	readOnly := sc.Risk == "" || sc.Risk == "read"
	destructive := sc.Risk == "high-risk-write"
	desc := strings.TrimSpace(sc.Description)
	if desc == "" {
		desc = sc.Service + " " + sc.Command
	}
	supportsUser, supportsBot := shortcutIdentitySupport(sc)
	userScopes := cloneNonEmpty(sc.ScopesForIdentity("user"))
	if len(userScopes) == 0 {
		userScopes = cloneNonEmpty(sc.Scopes)
	}
	botScopes := cloneNonEmpty(sc.ScopesForIdentity("bot"))
	if len(botScopes) == 0 {
		botScopes = cloneNonEmpty(sc.Scopes)
	}
	tool := &mcp.Tool{
		Name:        name,
		Description: desc,
		InputSchema: json.RawMessage(rawSchema),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			DestructiveHint: &destructive,
			IdempotentHint:  readOnly,
		},
	}
	return CompiledShortcut{
		ToolName:      name,
		Service:       sc.Service,
		Command:       sc.Command,
		Description:   desc,
		Risk:          sc.Risk,
		ReadOnly:      readOnly,
		Destructive:   destructive,
		SupportsUser:  supportsUser,
		SupportsBot:   supportsBot,
		UserScopes:    userScopes,
		BotScopes:     botScopes,
		Flags:         flags,
		Tool:          tool,
		PriorityScore: scoreShortcut(sc.Service, sc.Command, readOnly),
	}, nil
}

func compileFlagSchema(sc common.Shortcut, f common.Flag) (dynamicObject, bool) {
	if sc.PrintFlagSchema != nil {
		if raw, err := sc.PrintFlagSchema(f.Name); err == nil && len(raw) > 0 {
			if explicit, ok := compileExplicitFlagSchema(raw, f.Desc); ok {
				return explicit, true
			}
		}
	}
	prop := make(dynamicObject)
	switch f.Type {
	case "int_array":
		prop["type"] = "array"
		prop["items"] = dynamicObject{"type": "integer"}
	case "string_array", "string_slice":
		prop["type"] = "array"
		prop["items"] = dynamicObject{"type": "string"}
	default:
		prop["type"] = inferFlagJSONType(f.Type)
	}
	if len(f.Enum) > 0 {
		prop["enum"] = append([]string(nil), f.Enum...)
	}
	if desc := strings.TrimSpace(f.Desc); desc != "" {
		prop["description"] = desc
	}
	if isWorkspaceFileFlag(f.Name) {
		hint := "Pass a workspace-relative path (e.g. report.pdf, inputs/attachments/..., downloads/out.pdf); no scheme prefix or leading '/'."
		if existing, ok := prop["description"].(string); ok && existing != "" {
			prop["description"] = existing + " " + hint
		} else {
			prop["description"] = hint
		}
	}
	return prop, false
}

func isWorkspaceFileFlag(flagName string) bool {
	switch strings.ToLower(strings.TrimSpace(flagName)) {
	case "file", "image", "output", "out", "media":
		return true
	default:
		return false
	}
}

func compileExplicitFlagSchema(raw []byte, desc string) (dynamicObject, bool) {
	var parsed dynamicObject
	if json.Unmarshal(raw, &parsed) != nil {
		return nil, false
	}
	sanitized := sanitizeJSONSchemaMap(parsed)
	if _, ok := sanitized["type"]; !ok {
		return nil, false
	}
	if _, hasDesc := sanitized["description"]; !hasDesc && strings.TrimSpace(desc) != "" {
		sanitized["description"] = strings.TrimSpace(desc)
	}
	return sanitized, true
}

func inferFlagJSONType(flagType string) string {
	switch flagType {
	case "bool":
		return "boolean"
	case "int":
		return "integer"
	case "float64":
		return "number"
	default:
		return "string"
	}
}

func sanitizeJSONSchemaMap(in dynamicObject) dynamicObject {
	out := make(dynamicObject, len(in))
	for k, v := range in {
		switch k {
		case "type", "description", "properties", "items", "required", "enum", "additionalProperties", "oneOf", "anyOf", "default":
			out[k] = sanitizeSchemaField(k, v)
		}
	}
	if _, hasType := out["type"]; !hasType {
		if _, hasOneOf := out["oneOf"]; hasOneOf {
			return out
		}
		if _, hasAnyOf := out["anyOf"]; hasAnyOf {
			return out
		}
		out["type"] = "object"
	}
	return out
}

func sanitizeSchemaField(k string, v dynamicValue) dynamicValue {
	switch typed := v.(type) {
	case dynamicObject:
		if k != "properties" {
			return sanitizeJSONSchemaMap(typed)
		}
		return sanitizeNestedObject(typed)
	case []dynamicValue:
		if k != "oneOf" && k != "anyOf" {
			return typed
		}
		return sanitizeNestedSlice(typed)
	default:
		return v
	}
}

func sanitizeNestedObject(obj dynamicObject) dynamicObject {
	props := make(dynamicObject, len(obj))
	for pk, pv := range obj {
		if pm, ok := pv.(dynamicObject); ok {
			props[pk] = sanitizeJSONSchemaMap(pm)
			continue
		}
		props[pk] = pv
	}
	return props
}

func sanitizeNestedSlice(list []dynamicValue) []dynamicValue {
	variants := make([]dynamicValue, 0, len(list))
	for _, item := range list {
		if im, ok := item.(dynamicObject); ok {
			variants = append(variants, sanitizeJSONSchemaMap(im))
		}
	}
	return variants
}

func scoreShortcut(service, command string, readOnly bool) int {
	domainWeights := map[string]int{
		"im":         900,
		"doc":        880,
		"drive":      860,
		"wiki":       840,
		"base":       820,
		"sheets":     800,
		"calendar":   780,
		"task":       760,
		"minutes":    740,
		"contact":    720,
		"vc":         650,
		"mail":       600,
		"okr":        580,
		"slides":     560,
		"markdown":   540,
		"note":       520,
		"whiteboard": 500,
	}
	score := domainWeights[service]
	if readOnly {
		score += 40
	}
	coreVerbs := []string{"fetch", "get", "list", "search", "read", "create", "send", "reply", "update", "append", "upload", "download"}
	lower := strings.ToLower(command)
	for i, verb := range coreVerbs {
		if strings.Contains(lower, verb) {
			score += 30 - i
			break
		}
	}
	return score
}

func cloneNonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" && !slices.Contains(out, trimmed) {
			out = append(out, trimmed)
		}
	}
	return out
}

func buildMetaTools() []*mcp.Tool {
	trueVal := true
	falseVal := false
	mustTool := func(name, desc string, schema dynamicObject, readOnly, destructive bool) *mcp.Tool {
		raw, _ := json.Marshal(schema)
		return &mcp.Tool{
			Name:        name,
			Description: desc,
			InputSchema: json.RawMessage(raw),
			Annotations: &mcp.ToolAnnotations{
				ReadOnlyHint:    readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  readOnly,
			},
		}
	}
	return []*mcp.Tool{
		mustTool(ToolConnectionsList, "List authorized Lark/Feishu personal connections in this workspace (safe IDs and granted scopes only).", dynamicObject{
			"type":                 "object",
			"properties":           dynamicObject{},
			"additionalProperties": falseVal,
		}, trueVal, falseVal),
		mustTool(ToolSkillRead, "Read official Lark workflow Skill documentation adapted for MCP execution. Omit skill_name to list available skills.", dynamicObject{
			"type": "object",
			"properties": dynamicObject{
				"skill_name": dynamicObject{"type": "string", "description": "Skill name such as lark-shared, lark-docs, or lark-im"},
				"path":       dynamicObject{"type": "string", "description": "Relative markdown path inside the skill, default SKILL.md"},
			},
			"additionalProperties": falseVal,
		}, trueVal, falseVal),
		mustTool(ToolAPISchema, "Inspect Lark/Feishu OpenAPI method parameters and required scopes when no dedicated tool covers an operation.", dynamicObject{
			"type": "object",
			"properties": dynamicObject{
				"path": dynamicObject{"type": "string", "description": "Catalog path such as im.messages.reply, drive.v1.permissionMember.create, or empty to list domains"},
			},
			"additionalProperties": falseVal,
		}, trueVal, falseVal),
		mustTool(ToolAPICall, "Fallback caller for Lark/Feishu OpenAPI endpoints that do not have a dedicated shortcut tool.", dynamicObject{
			"type": "object",
			"properties": dynamicObject{
				"method":        dynamicObject{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE"}},
				"path":          dynamicObject{"type": "string", "description": "OpenAPI path starting with /open-apis/"},
				"params":        dynamicObject{"type": "object", "description": "URL query parameters"},
				"data":          dynamicObject{"type": "object", "description": "JSON request body or form fields when file is provided"},
				"file":          dynamicObject{"type": "string", "description": "Workspace-relative file path for multipart upload ([field=]path, e.g. report.pdf or inputs/attachments/...); no scheme prefix or leading '/'"},
				"output":        dynamicObject{"type": "string", "description": "Workspace-relative file path to save binary download responses (e.g. downloads/out.pdf); no scheme prefix or leading '/'"},
				"page_all":      dynamicObject{"type": "boolean"},
				"page_size":     dynamicObject{"type": "integer"},
				"connection_id": dynamicObject{"type": "string"},
			},
			"required":             []string{"method", "path"},
			"additionalProperties": falseVal,
		}, falseVal, trueVal),
	}
}

func (r *Registry) Lookup(name string) (CompiledShortcut, bool) {
	sc, ok := r.byName[name]
	return sc, ok
}
