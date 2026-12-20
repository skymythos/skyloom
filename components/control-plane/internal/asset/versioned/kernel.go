// Package versioned owns the mechanical lifecycle shared by versioned workflow
// definitions. Domain packages remain responsible for names, specs, scopes,
// authorization, persistence, and domain-specific operations.
package versioned

import (
	"regexp"
	"strings"
	"time"
)

var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

type Violation uint8

const (
	ViolationNone Violation = iota
	ViolationInvalid
	ViolationNotFound
	ViolationRevisionConflict
	ViolationVersionExists
)

type Draft[S any] struct {
	Spec             S      `json:"spec"`
	Revision         uint64 `json:"revision"`
	BaseVersion      string `json:"baseVersion,omitempty"`
	SuggestedVersion string `json:"suggestedVersion,omitempty"`
	UpdatedAt        string `json:"updatedAt"`
}

type Release[S any] struct {
	Spec        S      `json:"spec"`
	Version     string `json:"version"`
	Digest      string `json:"digest"`
	PublishedAt string `json:"publishedAt"`
	Notes       string `json:"notes"`
}

type State[S any] struct {
	Draft       *Draft[S]
	Releases    []Release[S]
	Tags        map[string]string
	TagRevision uint64
}

type Engine[S any] struct {
	Clone  func(S) S
	Digest func(S) (string, error)
	Now    func() time.Time
}

type SaveDraftRequest[S any] struct {
	ExpectedRevision uint64
	BaseVersion      string
	SuggestedVersion string
	Spec             S
}

type PublishRequest struct {
	ExpectedRevision    uint64
	ExpectedTagRevision uint64
	Version             string
	Notes               string
	UpdateLatest        bool
}

type MoveTagRequest struct {
	Tag                 string
	Version             string
	ExpectedTagRevision uint64
}

func ValidSemVer(value string) bool {
	return semverPattern.MatchString(value)
}

func (e Engine[S]) SaveDraft(state State[S], request SaveDraftRequest[S]) (State[S], Violation) {
	if request.SuggestedVersion != "" && !ValidSemVer(request.SuggestedVersion) {
		return State[S]{}, ViolationInvalid
	}
	state = e.cloneState(state)
	current := uint64(0)
	if state.Draft != nil {
		current = state.Draft.Revision
	}
	if current != request.ExpectedRevision {
		return State[S]{}, ViolationRevisionConflict
	}
	state.Draft = &Draft[S]{
		Spec:             e.clone(request.Spec),
		Revision:         current + 1,
		BaseVersion:      strings.TrimSpace(request.BaseVersion),
		SuggestedVersion: strings.TrimSpace(request.SuggestedVersion),
		UpdatedAt:        e.now().UTC().Format(time.RFC3339),
	}
	return state, ViolationNone
}

func (e Engine[S]) DiscardDraft(state State[S], expectedRevision uint64) (State[S], bool, Violation) {
	if state.Draft == nil {
		return State[S]{}, false, ViolationNotFound
	}
	if state.Draft.Revision != expectedRevision {
		return State[S]{}, false, ViolationRevisionConflict
	}
	state = e.cloneState(state)
	if len(state.Releases) == 0 {
		return state, true, ViolationNone
	}
	state.Draft = nil
	return state, false, ViolationNone
}

func (e Engine[S]) Publish(state State[S], request PublishRequest) (State[S], Violation, error) {
	if !ValidSemVer(request.Version) || strings.TrimSpace(request.Notes) == "" {
		return State[S]{}, ViolationInvalid, nil
	}
	if state.Draft == nil {
		return State[S]{}, ViolationNotFound, nil
	}
	if state.Draft.Revision != request.ExpectedRevision || (request.UpdateLatest && state.TagRevision != request.ExpectedTagRevision) {
		return State[S]{}, ViolationRevisionConflict, nil
	}
	for _, release := range state.Releases {
		if release.Version == request.Version {
			return State[S]{}, ViolationVersionExists, nil
		}
	}
	digest, err := e.Digest(state.Draft.Spec)
	if err != nil {
		return State[S]{}, ViolationNone, err
	}
	state = e.cloneState(state)
	release := Release[S]{
		Spec:        e.clone(state.Draft.Spec),
		Version:     request.Version,
		Digest:      digest,
		PublishedAt: e.now().UTC().Format(time.RFC3339),
		Notes:       strings.TrimSpace(request.Notes),
	}
	state.Releases = append([]Release[S]{release}, state.Releases...)
	state.Draft = nil
	if request.UpdateLatest {
		state.Tags["latest"] = request.Version
		state.TagRevision++
	}
	return state, ViolationNone, nil
}

func (e Engine[S]) MoveTag(state State[S], request MoveTagRequest) (State[S], Violation) {
	if strings.TrimSpace(request.Tag) == "" || !ValidSemVer(request.Version) {
		return State[S]{}, ViolationInvalid
	}
	if state.TagRevision != request.ExpectedTagRevision {
		return State[S]{}, ViolationRevisionConflict
	}
	found := false
	for _, release := range state.Releases {
		found = found || release.Version == request.Version
	}
	if !found {
		return State[S]{}, ViolationNotFound
	}
	state = e.cloneState(state)
	state.Tags[request.Tag] = request.Version
	state.TagRevision++
	return state, ViolationNone
}

func (e Engine[S]) cloneState(state State[S]) State[S] {
	clone := State[S]{TagRevision: state.TagRevision, Tags: make(map[string]string, len(state.Tags)), Releases: make([]Release[S], len(state.Releases))}
	for key, value := range state.Tags {
		clone.Tags[key] = value
	}
	for index, release := range state.Releases {
		release.Spec = e.clone(release.Spec)
		clone.Releases[index] = release
	}
	if state.Draft != nil {
		draft := *state.Draft
		draft.Spec = e.clone(draft.Spec)
		clone.Draft = &draft
	}
	return clone
}

func (e Engine[S]) clone(value S) S {
	if e.Clone == nil {
		return value
	}
	return e.Clone(value)
}

func (e Engine[S]) now() time.Time {
	if e.Now == nil {
		return time.Now()
	}
	return e.Now()
}
