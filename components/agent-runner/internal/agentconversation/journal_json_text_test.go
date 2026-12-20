package agentconversation

import (
	"reflect"
	"testing"
)

func TestJournalRebuildPreservesJSONFunctionText(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	for _, query := range []string{
		`INSERT INTO metadata(key,value) VALUES('json-object',json('{"nested":{"value":1}}'))`,
		`INSERT INTO metadata(key,value) VALUES('json-array',json_array('text',1))`,
		`UPDATE messages SET document=json_set('{"text":"中文"}','$.status','updated') WHERE id='msg-1'`,
		`UPDATE conversations SET document=json_set(document,'$.title','updated') WHERE id='conv-1'`,
	} {
		if _, err := s.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	before := journalSnapshot(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	reopened := openJournalStore(t, root)
	if after := journalSnapshot(t, reopened); !reflect.DeepEqual(before, after) {
		t.Fatalf("JSON text changed after journal replay\nbefore=%+v\nafter=%+v", before, after)
	}
}
