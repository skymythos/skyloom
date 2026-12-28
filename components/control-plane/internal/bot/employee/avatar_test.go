package employee

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type avatarStore struct {
	Store
	value    Instance
	receipts map[string]CommandReceipt
	owner    string
	fail     error
}
type avatarTransaction struct {
	Transaction
	store *avatarStore
}

func (s *avatarStore) Get(_ context.Context, owner, id string) (Instance, error) {
	if s.value.OwnerUserID != owner || s.value.EmployeeID != id {
		return Instance{}, ErrNotFound
	}
	return s.value, nil
}
func (s *avatarStore) Transaction(_ context.Context, owner string, run func(Transaction) error) error {
	s.owner = owner
	value := s.value
	err := run(avatarTransaction{store: s})
	if err != nil {
		s.value = value
	}
	return err
}
func (t avatarTransaction) Get(id string) (Instance, error) {
	if t.store.value.EmployeeID != id || t.store.value.OwnerUserID != t.store.owner {
		return Instance{}, ErrNotFound
	}
	return t.store.value, nil
}
func (t avatarTransaction) Save(v Instance) error {
	if t.store.fail != nil {
		return t.store.fail
	}
	t.store.value = v
	return nil
}
func (t avatarTransaction) Receipt(key string) (CommandReceipt, error) {
	v, ok := t.store.receipts[key]
	if !ok {
		return CommandReceipt{}, ErrNotFound
	}
	return v, nil
}
func (t avatarTransaction) SaveReceipt(key string, v CommandReceipt) error {
	t.store.receipts[key] = v
	return nil
}
func newAvatarService() (*Service, *avatarStore) {
	store := &avatarStore{value: Instance{EmployeeID: "employee", OwnerUserID: "alice", Kind: Professional, Lifecycle: Active, Revision: 1}, receipts: map[string]CommandReceipt{}}
	store.value.Configuration = &Configuration{Instructions: "Review", Capabilities: []CapabilityRef{}}
	return New(Config{Store: store, Now: func() time.Time { return time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC) }}), store
}
func TestSetAvatarPersistsReplaysAndResets(t *testing.T) {
	service, store := newAvatarService()
	p := iam.Principal{SubjectID: "alice"}
	request := SetAvatarRequest{EmployeeID: "employee", ExpectedRevision: 1, AvatarPreset: "cloud-rose"}
	first, err := service.SetAvatar(t.Context(), p, "key", request)
	if err != nil || first.AvatarPreset != "cloud-rose" || first.Revision != 2 || first.UpdatedAt.IsZero() {
		t.Fatalf("save = %#v %v", first, err)
	}
	replay, err := service.SetAvatar(t.Context(), p, "key", request)
	if err != nil || replay.Revision != 2 || store.value.Revision != 2 {
		t.Fatalf("replay = %#v %v", replay, err)
	}
	request.AvatarPreset = "cloud-blue"
	if _, err = service.SetAvatar(t.Context(), p, "key", request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("payload conflict = %v", err)
	}
	request.AvatarPreset = ""
	request.ExpectedRevision = 2
	reset, err := service.SetAvatar(t.Context(), p, "reset", request)
	if err != nil || reset.AvatarPreset != "" || reset.Revision != 3 {
		t.Fatalf("reset = %#v %v", reset, err)
	}
	retired, err := service.Retire(t.Context(), p, "retire", LifecycleRequest{EmployeeID: "employee", ExpectedRevision: 3})
	if err != nil || retired.AvatarPreset != "" {
		t.Fatalf("retire = %#v %v", retired, err)
	}
}
func TestSetAvatarRejectsInvalidMutation(t *testing.T) {
	cases := []struct {
		name, preset, owner string
		kind                Kind
		revision            uint64
		want                error
	}{
		{"root", "cloud-rose", "alice", Root, 1, ErrInvalid},
		{"foreign", "cloud-rose", "bob", Professional, 1, ErrNotFound},
		{"stale", "cloud-rose", "alice", Professional, 2, ErrRevisionConflict},
		{"missing revision", "cloud-rose", "alice", Professional, 0, ErrInvalid},
		{"reserved", "grok-bot", "alice", Professional, 1, ErrInvalid},
		{"missing color", "sphere-", "alice", Professional, 1, ErrInvalid},
		{"missing shape", "-rose", "alice", Professional, 1, ErrInvalid},
		{"extra segment", "sphere-rose-extra", "alice", Professional, 1, ErrInvalid},
		{"anonymous", "cloud-rose", "", Professional, 1, ErrForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service, store := newAvatarService()
			store.value.Kind = c.kind
			_, err := service.SetAvatar(t.Context(), iam.Principal{SubjectID: c.owner}, "key", SetAvatarRequest{EmployeeID: "employee", ExpectedRevision: c.revision, AvatarPreset: c.preset})
			if !errors.Is(err, c.want) || store.value.Revision != 1 || len(store.receipts) != 0 {
				t.Fatalf("error/state = %v %#v", err, store)
			}
		})
	}
}
func TestSetAvatarAllowedPresetsAndSaveFailure(t *testing.T) {
	presets := []string{"", "cloud-amber", "cloud-rose", "cloud-violet", "cloud-cyan", "cloud-lime", "cloud-blue"}
	for _, shape := range []string{"spark", "mochi", "bloom", "clover", "shield", "dome", "hexagon", "pebble", "squircle", "sphere", "cube", "capsule", "cylinder", "cone", "diamond"} {
		for _, color := range []string{"amber", "rose", "violet", "cyan", "lime", "blue"} {
			presets = append(presets, shape+"-"+color)
		}
	}
	for _, material := range []string{"flat", "plush", "sticker", "matrix"} {
		presets = append(presets, "spark-violet-"+material, "cloud-blue-"+material)
	}
	for _, preset := range presets {
		service, _ := newAvatarService()
		if _, err := service.SetAvatar(t.Context(), iam.Principal{SubjectID: "alice"}, "key", SetAvatarRequest{EmployeeID: "employee", ExpectedRevision: 1, AvatarPreset: preset}); err != nil {
			t.Fatalf("%s: %v", preset, err)
		}
	}
	service, store := newAvatarService()
	store.fail = ErrUnavailable
	if _, err := service.SetAvatar(t.Context(), iam.Principal{SubjectID: "alice"}, "key", SetAvatarRequest{EmployeeID: "employee", ExpectedRevision: 1, AvatarPreset: "cloud-cyan"}); !errors.Is(err, ErrUnavailable) || len(store.receipts) != 0 || store.value.Revision != 1 {
		t.Fatalf("save failure = %v %#v", err, store)
	}
}

func TestRoleAvatarPresetCompatibility(t *testing.T) {
	for _, preset := range []string{"sphere-amber", "diamond-blue", "cloud-rose"} {
		if got := roleAvatarPreset(TemplateDescriptor{TemplateID: "template", AvatarPreset: preset}); got != preset {
			t.Fatalf("preset %s became %s", preset, got)
		}
	}
	// Fixed historical seed output protects existing employees' default identity.
	if got := roleAvatarPreset(TemplateDescriptor{TemplateID: "template"}); got != "cloud-cyan" {
		t.Fatalf("legacy seed changed: %s", got)
	}
}

func TestHireCopiesAvatarAndKeepsDirectHireReadOnly(t *testing.T) {
	service, store := newAvatarService()
	service.roles = &currentTemplate{configuration: Configuration{Instructions: "Review", Capabilities: []CapabilityRef{}}, avatarPreset: "diamond-blue"}
	principal := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	view, err := service.Hire(t.Context(), principal, "hire", HireRequest{TemplateID: "template", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || view.AvatarPreset != "diamond-blue" || store.value.AvatarPreset != "diamond-blue" || !view.ReadOnly {
		t.Fatalf("hire lost avatar: %+v %v", view, err)
	}
	if _, err = service.SetAvatar(t.Context(), principal, "avatar", SetAvatarRequest{EmployeeID: view.EmployeeID, ExpectedRevision: view.Revision, AvatarPreset: "sphere-rose"}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("direct hire avatar change = %v", err)
	}
}
