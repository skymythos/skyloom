package chatcontent

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestComposerCheckpointResumesPartIdentityRevisionAndOwnership(t *testing.T) {
	var original Composer
	original.AppendText("说明")
	original.Present("call", document("初始"))
	original.Present("call", document("更新"))
	original.AppendText("结论")
	encoded, err := json.Marshal(original.Checkpoint())
	if err != nil {
		t.Fatal(err)
	}
	var state ComposerCheckpoint
	if err = json.Unmarshal(encoded, &state); err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreComposer(state)
	if err != nil {
		t.Fatal(err)
	}
	state.Parts[1].Candidate[0] = '!'
	for _, producer := range []*Composer{&original, &restored} {
		producer.RemoveUI("call")
		producer.Present("new", document("新工具"))
		producer.AppendText("续写")
		producer.Present("new", document("新修订"))
	}
	if !reflect.DeepEqual(original.Checkpoint(), restored.Checkpoint()) {
		t.Fatalf("resumed state diverged: %+v / %+v", original.Checkpoint(), restored.Checkpoint())
	}
}

func TestRestoreComposerRejectsCorruptOrUnsupportedCheckpoint(t *testing.T) {
	var source Composer
	source.AppendText("文字")
	source.Present("call", document("工具"))
	for _, corrupt := range []func(*ComposerCheckpoint){
		func(s *ComposerCheckpoint) { s.Version++ },
		func(s *ComposerCheckpoint) { s.TextCount++ },
		func(s *ComposerCheckpoint) { s.Parts = append(s.Parts, s.Parts[0]) },
		func(s *ComposerCheckpoint) { s.Parts[0].ID = "text-2" },
		func(s *ComposerCheckpoint) { s.Parts[1].Revision = 0 },
		func(s *ComposerCheckpoint) { s.Parts[1].Candidate = json.RawMessage(`{}`) },
	} {
		state := source.Checkpoint()
		corrupt(&state)
		if _, err := RestoreComposer(state); !errors.Is(err, ErrInvalidCheckpoint) {
			t.Fatalf("corrupt state accepted: %+v %v", state, err)
		}
	}
	var empty Composer
	if _, err := RestoreComposer(empty.Checkpoint()); err != nil {
		t.Fatal(err)
	}
}
