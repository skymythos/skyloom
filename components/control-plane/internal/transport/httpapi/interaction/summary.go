package interactionhttp

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const inboxWindowHeader = "X-Fusion-Inbox-Window"

var (
	fullWindow  = regexp.MustCompile(`^v1\.([1-9][0-9]?)\.([0-9a-f]{64})$`)
	mixedWindow = regexp.MustCompile(`^v2\.(0|[1-9][0-9]?)\.([1-9][0-9]{0,2})\.([0-9a-f]{64})$`)
)

func summaryWindow(raw string, limit int) domain.SummaryWindow {
	var w domain.SummaryWindow
	if parts := fullWindow.FindStringSubmatch(raw); parts != nil {
		w.FullPages, _ = strconv.Atoi(parts[1])
		w.KnownRevision = parts[2]
	} else if parts := mixedWindow.FindStringSubmatch(raw); parts != nil {
		w.FullPages, _ = strconv.Atoi(parts[1])
		w.SmallPages, _ = strconv.Atoi(parts[2])
		w.KnownRevision = parts[3]
	}
	if !w.Valid(limit) {
		return domain.SummaryWindow{}
	}
	return w
}

func writeWindow(w http.ResponseWriter, tags []string, window domain.SummaryWindow, first string) {
	if len(tags) < 2 || len(tags) > window.FullPages+window.SmallPages || tags[0] != first {
		return
	}
	if window.SmallPages == 0 {
		w.Header().Set(inboxWindowHeader, "v1."+strings.Join(tags, "."))
		return
	}
	var value strings.Builder
	value.WriteString("v2")
	for _, digest := range tags {
		if len(digest) != 64 {
			return
		}
		value.WriteByte('.')
		value.WriteString(digest[:32])
	}
	w.Header().Set(inboxWindowHeader, value.String())
}

func (h *Handler) listItems(w http.ResponseWriter, r *http.Request, scope domain.Scope, options domain.ListOptions) {
	options.Summary = r.Header.Get("X-Fusion-Inbox-View") == "summary-v1" && options.TaskID == ""
	if options.Summary && options.Cursor == "" {
		options.Window = summaryWindow(r.Header.Get(inboxWindowHeader), options.Limit)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "X-Fusion-Inbox-View")
	w.Header().Add("Vary", inboxWindowHeader)
	page, err := h.items.List(r.Context(), scope, options)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if options.Summary && page.SnapshotVersion != "" {
		digest, err := page.SummaryDigest(scope, options.Cursor, options.Limit)
		if err != nil {
			writeError(w, r, domain.ErrUnavailable)
			return
		}
		w.Header().Set("X-Fusion-Inbox-Revision", page.SnapshotVersion)
		writeWindow(w, page.WindowDigests, options.Window, digest)
		if response.InboxNotModified(w, r, digest) {
			return
		}
	}
	response.OK(w, r, page)
}
