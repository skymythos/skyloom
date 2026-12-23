// Package e2bpool manages standard E2B cluster clients and per-cluster template build releases.
package e2bpool

import (
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

var (
	ErrClusterNotFound  = errors.New("e2b cluster not found in pool")
	ErrInvalidConfig    = errors.New("invalid e2b cluster config")
	ErrTemplateNotReady = errors.New("e2b template is not ready for cluster")
)

// ClusterRole classifies which Fusion product domain uses an E2B sandbox cluster.
type ClusterRole string

const (
	RoleTask       ClusterRole = "task"
	RoleAutomation ClusterRole = "automation"
	RoleSkybot     ClusterRole = "skybot"
	RoleGeneral    ClusterRole = "general"
)

// TemplateState tracks per-cluster template materialization status.
type TemplateState string

const (
	TemplateBuilding TemplateState = "building"
	TemplateReady    TemplateState = "ready"
	TemplateFailed   TemplateState = "failed"
)

// ClusterConfig binds one clusterID in the runtime catalog to a standard E2B API + envd proxy endpoint.
type ClusterConfig struct {
	ClusterID       string
	Role            ClusterRole
	ClientConfig    e2bclient.Config
	DefaultTemplate string
}

// TemplateRelease records one (cluster, logical_key, image_digest) -> e2b_template_id mapping.
type TemplateRelease struct {
	ClusterID          string        `json:"clusterId"`
	LogicalTemplateKey string        `json:"logicalTemplateKey"`
	E2BTemplateID      string        `json:"e2bTemplateId"`
	ImageDigest        string        `json:"imageDigest"`
	State              TemplateState `json:"state"`
	LastError          string        `json:"lastError,omitempty"`
	UpdatedAt          time.Time     `json:"updatedAt"`
}
