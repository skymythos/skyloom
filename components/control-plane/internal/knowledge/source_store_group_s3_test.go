package knowledge_test

import (
	"context"
	"encoding/xml"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type groupS3Listing struct {
	XMLName     xml.Name        `xml:"ListBucketResult"`
	Name        string          `xml:"Name"`
	Prefix      string          `xml:"Prefix"`
	IsTruncated bool            `xml:"IsTruncated"`
	Next        string          `xml:"NextContinuationToken,omitempty"`
	Contents    []groupS3Object `xml:"Contents"`
}

type groupS3Object struct {
	Key string `xml:"Key"`
}

func TestS3GroupContentDeletionPaginatesAndPropagatesFailures(t *testing.T) {
	for _, scenario := range []string{"pages", "list-denied", "delete-denied", "out-of-scope"} {
		t.Run(scenario, func(t *testing.T) {
			pages, deleted := 0, []string{}
			server := httptest.NewServer(groupS3DeleteHandler(t, scenario, &pages, &deleted))
			t.Cleanup(server.Close)
			store, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "fusion", AccessKey: "test-access", SecretKey: "test-secret", Region: "us-east-1"})
			if err != nil {
				t.Fatal(err)
			}
			err = store.DeleteGroupContent(t.Context(), "group-a")
			if scenario == "pages" {
				if err != nil || pages != 2 || strings.Join(deleted, ",") != "org/groupchats/group-a/first,org/groupchats/group-a/second" {
					t.Fatalf("pages=%d deleted=%v err=%v", pages, deleted, err)
				}
			} else if err == nil {
				t.Fatal("object deletion failure was hidden")
			}
			if scenario == "out-of-scope" && (!errors.Is(err, knowledge.ErrInvalid) || len(deleted) != 0) {
				t.Fatalf("foreign prefix removed: %v %v", deleted, err)
			}
		})
	}
	var store *knowledge.S3SourceObjectStore
	if err := store.DeleteGroupContent(context.Background(), "group-a"); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("nil store: %v", err)
	}
}

func groupS3DeleteHandler(t *testing.T, scenario string, pages *int, deleted *[]string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if scenario == "delete-denied" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			*deleted = append(*deleted, strings.TrimPrefix(r.URL.Path, "/fusion/"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if scenario == "list-denied" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		*pages++
		prefix := r.URL.Query().Get("prefix")
		if prefix != "org/groupchats/group-a/" {
			t.Errorf("unsafe prefix: %q", prefix)
		}
		listing := groupS3Listing{Name: "fusion", Prefix: prefix}
		if r.URL.Query().Get("continuation-token") == "" {
			listing.Contents = []groupS3Object{{Key: prefix + "first"}}
			listing.IsTruncated, listing.Next = true, "next-page"
		} else {
			listing.Contents = []groupS3Object{{Key: prefix + "second"}}
		}
		if scenario == "out-of-scope" {
			listing.Contents = []groupS3Object{{Key: "org/groupchats/group-ab/private"}}
		}
		w.Header().Set("Content-Type", "application/xml")
		if err := xml.NewEncoder(w).Encode(listing); err != nil {
			t.Error(err)
		}
	}
}
