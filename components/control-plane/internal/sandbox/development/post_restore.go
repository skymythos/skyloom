package developmentenvironment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const postRestorePath = "/internal/v1/lifecycle/post-restore"

// PostRestoreRequest carries the monotonic restore epoch and refreshed
// non-persisted credentials sent to a memory-restored Runner.
type PostRestoreRequest struct {
	RestoreEpoch uint64            `json:"restoreEpoch"`
	Credentials  map[string]string `json:"credentials,omitempty"`
}

// PostRestoreTarget identifies the restored Runner endpoint and ownership headers.
type PostRestoreTarget struct {
	OwnerID     string
	Generation  uint64
	PodIP       string
	Port        int32
	BearerToken string
}

// PostRestoreNotifier notifies a restored Runner after memory wake so it can
// refresh credentials, reset idle HTTP connection pools, and record activity.
type PostRestoreNotifier interface {
	NotifyPostRestore(ctx context.Context, target PostRestoreTarget, req PostRestoreRequest) error
}

type httpPostRestoreNotifier struct {
	client *http.Client
}

func newHTTPPostRestoreNotifier() PostRestoreNotifier {
	return &httpPostRestoreNotifier{
		client: safehttp.NewDirect(5 * time.Second),
	}
}

func (n *httpPostRestoreNotifier) NotifyPostRestore(ctx context.Context, target PostRestoreTarget, req PostRestoreRequest) error {
	if target.OwnerID == "" || target.Generation == 0 || net.ParseIP(target.PodIP) == nil || target.Port <= 0 {
		return errors.New("post-restore endpoint is unavailable")
	}
	if req.RestoreEpoch == 0 {
		return errors.New("post-restore epoch must be positive")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode post-restore request: %w", err)
	}
	endpoint := url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(target.PodIP, strconv.Itoa(int(target.Port))),
		Path:   postRestorePath,
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Forwarded-User", target.OwnerID)
	httpReq.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(target.Generation, 10))
	if target.BearerToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+target.BearerToken)
	}
	resp, err := n.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("post-restore rejected: HTTP %d", resp.StatusCode)
	}
	return nil
}
