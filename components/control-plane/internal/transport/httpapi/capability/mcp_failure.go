package capabilityhttp

import (
	"errors"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
)

type mcpFailureData struct {
	MissingKeys      []string `json:"missingKeys,omitempty"`
	UnauthorizedKeys []string `json:"unauthorizedKeys,omitempty"`
	EmployeeID       string   `json:"employeeId,omitempty"`
	UpstreamStatus   int      `json:"upstreamStatus,omitempty"`
	RPCCode          int      `json:"rpcCode,omitempty"`
}

// mcpFailureDetails 只返回已分类原因和数字，不把上游正文、地址或凭据带到公开接口。
func mcpFailureDetails(err error, code string) (string, *mcpFailureData) {
	var data *mcpFailureData
	ensure := func() *mcpFailureData {
		if data == nil {
			data = &mcpFailureData{}
		}
		return data
	}
	if unauth, ok := errors.AsType[*environmentconfig.EmployeeUnauthorizedKeysError](err); ok {
		ensure().MissingKeys = unauth.Keys
		ensure().UnauthorizedKeys = unauth.Keys
		ensure().EmployeeID = unauth.EmployeeID
	} else if missing, ok := errors.AsType[*environmentconfig.MissingKeysError](err); ok {
		ensure().MissingKeys = missing.Keys
	}
	if failure, ok := errors.AsType[*mcpgateway.Failure](err); ok {
		if failure.UpstreamStatus >= 100 && failure.UpstreamStatus <= 599 {
			ensure().UpstreamStatus = failure.UpstreamStatus
		}
		if failure.RPCCode != 0 {
			ensure().RPCCode = failure.RPCCode
		}
	}
	return mcpFailureInfo(code, data), data
}

func mcpFailureInfo(code string, data *mcpFailureData) string {
	switch code {
	case "missing_parameters":
		if data != nil && len(data.UnauthorizedKeys) > 0 {
			return "Authorize this employee on the workspace shared connection before discovery."
		}
		return "Configure the required connection parameters before discovery."
	case "upstream_http_error":
		if data != nil && data.UpstreamStatus != 0 {
			return fmt.Sprintf("Remote MCP returned HTTP %d.", data.UpstreamStatus)
		}
		return "Remote MCP rejected the HTTP request."
	case "upstream_protocol_error":
		if data != nil && data.RPCCode != 0 {
			return fmt.Sprintf("Remote MCP returned JSON-RPC error %d.", data.RPCCode)
		}
		return "Remote MCP rejected the protocol request."
	}
	messages := map[string]string{
		"missing_parameters":         "Configure the required personal connection parameters before discovery.",
		"authorization_required":     "Authorize this MCP connection before discovery.",
		"upstream_timeout":           "Remote MCP discovery timed out.",
		"upstream_dns_error":         "The remote MCP hostname could not be resolved.",
		"upstream_tls_error":         "The remote MCP TLS connection could not be verified.",
		"upstream_connection_failed": "The remote MCP connection could not be established.",
		"upstream_invalid_response":  "Remote MCP returned an invalid protocol response.",
		"upstream_limit_exceeded":    "Remote MCP declarations exceeded the discovery limits.",
		"endpoint_rejected":          "The remote MCP endpoint is blocked by the platform address policy.",
	}
	if message, ok := messages[code]; ok {
		return message
	}
	return "MCP connection could not be resolved."
}
