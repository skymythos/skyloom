package e2bclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// TemplateStep models one build step sent when triggering an E2B v2 template build.
type TemplateStep struct {
	Type  string   `json:"type"`
	Args  []string `json:"args,omitempty"`
	Force bool     `json:"force,omitempty"`
}

// StartTemplateBuildRequest models POST /v2/templates/{templateID}/builds/{buildID}.
type StartTemplateBuildRequest struct {
	FromImage string         `json:"fromImage"`
	StartCmd  string         `json:"startCmd,omitempty"`
	ReadyCmd  string         `json:"readyCmd,omitempty"`
	Steps     []TemplateStep `json:"steps,omitempty"`
	Force     bool           `json:"force,omitempty"`
}

// RequestTemplateBuild reserves a v2 template build ticket via POST /v2/templates.
func (c *Client) RequestTemplateBuild(ctx context.Context, req TemplateBuildRequest) (TemplateBuildTicket, error) {
	if !c.cfg.Capabilities.SupportsTemplateBuildV2 {
		return TemplateBuildTicket{}, fmt.Errorf("%w: Template Build v2 is not supported by runtime %q", ErrUnsupportedCapability, c.cfg.Capabilities.IsolationRuntime)
	}
	if strings.TrimSpace(req.FromImage) == "" {
		return TemplateBuildTicket{}, fmt.Errorf("%w: fromImage is required", ErrInvalidArgument)
	}
	var ticket TemplateBuildTicket
	if err := c.doControlJSON(ctx, "RequestTemplateBuild", http.MethodPost, "/v2/templates", nil, req, &ticket); err != nil {
		return TemplateBuildTicket{}, err
	}
	return ticket, nil
}

// StartTemplateBuild starts building a v2 template from an OCI digest via POST /v2/templates/{templateID}/builds/{buildID}.
func (c *Client) StartTemplateBuild(ctx context.Context, ticket TemplateBuildTicket, req StartTemplateBuildRequest) error {
	if !c.cfg.Capabilities.SupportsTemplateBuildV2 {
		return fmt.Errorf("%w: Template Build v2 is not supported by runtime %q", ErrUnsupportedCapability, c.cfg.Capabilities.IsolationRuntime)
	}
	if err := validateBuildTicket(ticket); err != nil {
		return err
	}
	if strings.TrimSpace(req.FromImage) == "" {
		return fmt.Errorf("%w: fromImage is required", ErrInvalidArgument)
	}
	path := fmt.Sprintf("/v2/templates/%s/builds/%s", url.PathEscape(ticket.TemplateID), url.PathEscape(ticket.BuildID))
	return c.doControlJSON(ctx, "StartTemplateBuild", http.MethodPost, path, nil, req, nil)
}

// GetTemplateBuildStatus queries v2 build progress via GET /v2/templates/{templateID}/builds/{buildID}/status.
func (c *Client) GetTemplateBuildStatus(ctx context.Context, ticket TemplateBuildTicket) (TemplateBuildInfo, error) {
	if err := validateBuildTicket(ticket); err != nil {
		return TemplateBuildInfo{}, err
	}
	path := fmt.Sprintf("/v2/templates/%s/builds/%s/status", url.PathEscape(ticket.TemplateID), url.PathEscape(ticket.BuildID))
	var info TemplateBuildInfo
	if err := c.doControlJSON(ctx, "GetTemplateBuildStatus", http.MethodGet, path, nil, nil, &info); err != nil {
		return TemplateBuildInfo{}, err
	}
	return info, nil
}

func validateBuildTicket(ticket TemplateBuildTicket) error {
	if strings.TrimSpace(ticket.TemplateID) == "" || strings.TrimSpace(ticket.BuildID) == "" {
		return fmt.Errorf("%w: templateID and buildID are required", ErrInvalidArgument)
	}
	return nil
}
