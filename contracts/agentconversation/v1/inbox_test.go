package agentconversationv1

import (
	"reflect"
	"testing"
)

func TestInboxQueryKindsExcludesExceptions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		q    InboxQuery
		want []string
	}{
		{name: "default", q: InboxQuery{Limit: 10}, want: []string{"question", "authorization"}},
		{name: "question", q: InboxQuery{Limit: 10, Kind: "question"}, want: []string{"question"}},
		{name: "authorization", q: InboxQuery{Limit: 10, Kind: "authorization"}, want: []string{"authorization"}},
		{name: "exception", q: InboxQuery{Limit: 10, Kind: "exception"}, want: nil},
		{name: "tracked", q: InboxQuery{Limit: 10, Kind: "exception", ItemIDs: []string{"id-1"}}, want: []string{"question", "authorization"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !tc.q.Valid() {
				t.Fatalf("expected valid query %+v", tc.q)
			}
			got := tc.q.Kinds()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Kinds() = %#v, want %#v", got, tc.want)
			}
		})
	}
}
