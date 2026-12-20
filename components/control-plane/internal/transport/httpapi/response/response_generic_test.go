package response_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func TestWriteMappedErrorAndPaginate(t *testing.T) {
	t.Parallel()

	errNotFound := errors.New("missing")
	errConflict := errors.New("conflict")
	defaultFault := response.Fault{Status: http.StatusInternalServerError, Code: "op.failed", Info: "failed"}
	rules := []response.ErrorRule{
		response.Rule(errNotFound, http.StatusNotFound, "op.not_found", "not found"),
		{Targets: []error{errConflict}, Fault: response.Fault{Status: http.StatusConflict, Code: "op.conflict"}, DynamicInfo: error.Error},
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	response.WriteMappedError(w, r, errConflict, defaultFault, rules...)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"op.conflict"`) || !strings.Contains(w.Body.String(), `"info":"conflict"`) {
		t.Fatalf("unexpected mapped conflict response: code=%d body=%s", w.Code, w.Body.String())
	}

	w2 := httptest.NewRecorder()
	response.WriteMappedError(w2, r, errors.New("boom"), defaultFault, rules...)
	if w2.Code != http.StatusInternalServerError || !strings.Contains(w2.Body.String(), `"code":"op.failed"`) {
		t.Fatalf("unexpected default response: code=%d body=%s", w2.Code, w2.Body.String())
	}

	items := []int{1, 2, 3, 4, 5}
	if got := response.Paginate(items, 2, 2); !slices.Equal(got, []int{3, 4}) {
		t.Fatalf("Paginate page 2 = %v", got)
	}
	if got := response.Paginate(items, 9, 2); len(got) != 0 || got == nil {
		t.Fatalf("Paginate out-of-range = %#v", got)
	}
}
