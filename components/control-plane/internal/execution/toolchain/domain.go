// Package toolchain owns enterprise-approved runtime releases, dependency
// source profiles, workspace policy, repository requirement detection, and the
// immutable lock frozen onto a Task. It deliberately contains no credentials.
package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const LockSchemaVersion = "fusion.io/toolchain-lock/v1alpha1"

var (
	ErrInvalid          = errors.New("invalid toolchain catalog value")
	ErrNotFound         = errors.New("toolchain catalog value not found")
	ErrForbidden        = errors.New("toolchain catalog operation forbidden")
	ErrRevisionConflict = errors.New("toolchain catalog revision conflict")
	ErrReleaseExists    = errors.New("toolchain release already exists")
	ErrNoMatch          = errors.New("no approved toolchain release satisfies the repository")
)

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	versionPattern  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){0,3}(?:[-+][0-9A-Za-z.-]+)?$`)
	platformPattern = regexp.MustCompile(`^linux/(?:amd64|arm64)$`)
	digestPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	envPattern      = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	commitPattern   = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

type Kind string

const (
	Java   Kind = "java"
	Go     Kind = "go"
	Rust   Kind = "rust"
	Python Kind = "python"
	NodeJS Kind = "nodejs"
	Maven  Kind = "maven"
	Gradle Kind = "gradle"
)

var orderedKinds = []Kind{Java, Go, Rust, Python, NodeJS, Maven, Gradle}

type Release struct {
	ID                string            `json:"id"`
	Kind              Kind              `json:"kind"`
	Version           string            `json:"version"`
	Platform          string            `json:"platform"`
	RunnerImageDigest string            `json:"runnerImageDigest"`
	Activation        map[string]string `json:"activation,omitempty"`
	PublishedBy       string            `json:"publishedBy"`
	PublishedAt       time.Time         `json:"publishedAt"`
}

type SourceProfile struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Endpoints      map[Kind]string `json:"endpoints"`
	PublicFallback bool            `json:"publicFallback"`
	CredentialRef  string          `json:"credentialRef,omitempty"`
	CARef          string          `json:"caRef,omitempty"`
	Revision       uint64          `json:"revision"`
	UpdatedBy      string          `json:"updatedBy"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

type WorkspacePolicy struct {
	WorkspaceID       string          `json:"workspaceId"`
	AllowedReleaseIDs []string        `json:"allowedReleaseIds"`
	Defaults          map[Kind]string `json:"defaults"`
	SourceProfileID   string          `json:"sourceProfileId"`
	Revision          uint64          `json:"revision"`
	UpdatedBy         string          `json:"updatedBy"`
	UpdatedAt         time.Time       `json:"updatedAt"`
}

type Input struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Component struct {
	Kind              Kind              `json:"kind"`
	ReleaseID         string            `json:"releaseId"`
	Version           string            `json:"version"`
	Platform          string            `json:"platform"`
	RunnerImageDigest string            `json:"runnerImageDigest"`
	Activation        map[string]string `json:"activation,omitempty"`
}

type FrozenSourceProfile struct {
	ID             string          `json:"id"`
	Revision       uint64          `json:"revision"`
	Endpoints      map[Kind]string `json:"endpoints"`
	PublicFallback bool            `json:"publicFallback"`
	CredentialRef  string          `json:"credentialRef,omitempty"`
	CARef          string          `json:"caRef,omitempty"`
}

type Lock struct {
	SchemaVersion      string              `json:"schemaVersion"`
	RepositoryRevision string              `json:"repositoryRevision"`
	PolicyRevision     uint64              `json:"policyRevision"`
	Platform           string              `json:"platform"`
	Inputs             []Input             `json:"inputs,omitempty"`
	Components         []Component         `json:"components"`
	SourceProfile      FrozenSourceProfile `json:"sourceProfile"`
}

func (r Release) Validate() error {
	if !idPattern.MatchString(r.ID) || !validKind(r.Kind) || !versionPattern.MatchString(r.Version) || !platformPattern.MatchString(r.Platform) || !digestPattern.MatchString(r.RunnerImageDigest) || !validActivation(r.Activation) {
		return ErrInvalid
	}
	return nil
}

func (p SourceProfile) Validate() error {
	if !idPattern.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || len(p.Endpoints) != len(orderedKinds) || !validRef(p.CredentialRef) || !validRef(p.CARef) {
		return ErrInvalid
	}
	for _, kind := range orderedKinds {
		if !validEndpoint(p.Endpoints[kind]) {
			return ErrInvalid
		}
	}
	return nil
}

func (p WorkspacePolicy) Validate() error {
	if !idPattern.MatchString(p.WorkspaceID) || !idPattern.MatchString(p.SourceProfileID) || len(p.AllowedReleaseIDs) == 0 || len(p.Defaults) != len(orderedKinds) {
		return ErrInvalid
	}
	allowed := map[string]struct{}{}
	for _, id := range p.AllowedReleaseIDs {
		if !idPattern.MatchString(id) {
			return ErrInvalid
		}
		if _, ok := allowed[id]; ok {
			return ErrInvalid
		}
		allowed[id] = struct{}{}
	}
	for _, kind := range orderedKinds {
		if _, ok := allowed[p.Defaults[kind]]; !ok {
			return ErrInvalid
		}
	}
	return nil
}

func (l Lock) Validate() error {
	if l.SchemaVersion != LockSchemaVersion || !commitPattern.MatchString(l.RepositoryRevision) || l.PolicyRevision == 0 || !platformPattern.MatchString(l.Platform) || len(l.Components) != len(orderedKinds) || l.SourceProfile.Revision == 0 {
		return ErrInvalid
	}
	if (SourceProfile{ID: l.SourceProfile.ID, Name: "frozen", Endpoints: l.SourceProfile.Endpoints, PublicFallback: l.SourceProfile.PublicFallback, CredentialRef: l.SourceProfile.CredentialRef, CARef: l.SourceProfile.CARef}).Validate() != nil {
		return ErrInvalid
	}
	seenKinds, seenInputs := map[Kind]struct{}{}, map[string]struct{}{}
	activation := map[string]string{}
	for _, component := range l.Components {
		if !validKind(component.Kind) || !idPattern.MatchString(component.ReleaseID) || !versionPattern.MatchString(component.Version) || component.Platform != l.Platform || !digestPattern.MatchString(component.RunnerImageDigest) || !validActivation(component.Activation) {
			return ErrInvalid
		}
		if _, ok := seenKinds[component.Kind]; ok {
			return ErrInvalid
		}
		seenKinds[component.Kind] = struct{}{}
		for name, value := range component.Activation {
			if current, ok := activation[name]; ok && current != value {
				return ErrInvalid
			}
			activation[name] = value
		}
	}
	for _, input := range l.Inputs {
		if !validInputPath(input.Path) || !digestPattern.MatchString(input.SHA256) {
			return ErrInvalid
		}
		if _, ok := seenInputs[input.Path]; ok {
			return ErrInvalid
		}
		seenInputs[input.Path] = struct{}{}
	}
	return nil
}

func (l Lock) Digest() (string, error) {
	canonical := cloneLock(l)
	if err := canonical.Validate(); err != nil {
		return "", err
	}
	sort.Slice(canonical.Inputs, func(i, j int) bool { return canonical.Inputs[i].Path < canonical.Inputs[j].Path })
	sort.Slice(canonical.Components, func(i, j int) bool { return canonical.Components[i].Kind < canonical.Components[j].Kind })
	payload, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func (l Lock) ActivationEnvironment() map[string]string {
	values := map[string]string{}
	for _, component := range l.Components {
		for name, value := range component.Activation {
			values[name] = value
		}
	}
	return values
}

func validKind(kind Kind) bool {
	for _, candidate := range orderedKinds {
		if kind == candidate {
			return true
		}
	}
	return false
}
func validActivation(values map[string]string) bool {
	for k, v := range values {
		if !envPattern.MatchString(k) || strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\r\n\x00") {
			return false
		}
	}
	return true
}
func validRef(v string) bool { return v == "" || idPattern.MatchString(v) }
func validEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
func validInputPath(v string) bool {
	return v != "" && !strings.HasPrefix(v, "/") && !strings.Contains(v, "..") && !strings.ContainsAny(v, "\\\x00\r\n")
}

func cloneLock(v Lock) Lock {
	v.Inputs = append([]Input(nil), v.Inputs...)
	v.Components = append([]Component(nil), v.Components...)
	for i := range v.Components {
		v.Components[i].Activation = cloneMap(v.Components[i].Activation)
	}
	v.SourceProfile.Endpoints = cloneEndpoints(v.SourceProfile.Endpoints)
	return v
}
func cloneMap(v map[string]string) map[string]string {
	out := make(map[string]string, len(v))
	for k, x := range v {
		out[k] = x
	}
	return out
}
func cloneEndpoints(v map[Kind]string) map[Kind]string {
	out := make(map[Kind]string, len(v))
	for k, x := range v {
		out[k] = x
	}
	return out
}

func wrapInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}
