package application

import (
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

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// groupSandboxActivity 只观察已提交的生命周期快照，load 不得重入 WithGroup：
// Activity 的调用方已持有群锁，观察失败必须阻止休眠。
type groupSandboxActivity struct {
	provider sandbox.Provider
	load     func(context.Context, string) (group.Record, error)
	client   *http.Client
	port     int32
}

func (a groupSandboxActivity) ActiveExecutions(ctx context.Context, groupID, environmentID string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if a.provider == nil || a.load == nil || groupID == "" || environmentID == "" {
		return false, errors.New("group activity dependencies are unavailable")
	}
	record, err := a.identityRecord(ctx, groupID, environmentID)
	if err != nil {
		return false, err
	}
	status, err := a.runtime(ctx, environmentID)
	if err != nil {
		return false, err
	}
	if !status.Ready || status.Phase != sandbox.PhaseRunning || net.ParseIP(status.PodIP) == nil {
		return false, errors.New("group activity runtime is unavailable")
	}
	return a.observe(ctx, record, status.PodIP)
}

func (a groupSandboxActivity) identityRecord(ctx context.Context, groupID, environmentID string) (group.Record, error) {
	record, err := a.load(ctx, groupID)
	if err != nil {
		return group.Record{}, fmt.Errorf("load group activity identity: %w", err)
	}
	if record.GroupChatID != groupID || record.EnvironmentID != environmentID || record.Generation == 0 {
		return group.Record{}, errors.New("group activity identity mismatch")
	}
	return record, nil
}

func (a groupSandboxActivity) observe(ctx context.Context, record group.Record, podIP string) (active bool, err error) {
	port := a.port
	if port == 0 {
		port = 8081
	}
	if port < 1 || port > 65535 {
		return false, errors.New("invalid group activity port")
	}
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(podIP, strconv.Itoa(int(port))), Path: "/internal/v1/runtime-activity"}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false, err
	}
	request.Header.Set("X-Fusion-Group-Id", record.GroupChatID)
	request.Header.Set("X-Forwarded-User", record.GroupChatID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(record.Generation, 10))
	client := http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	if a.client != nil {
		client = *a.client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return false, fmt.Errorf("observe group runtime activity: %w", err)
	}
	defer func() {
		if closeErr := response.Body.Close(); closeErr != nil {
			active = false
			err = errors.Join(err, fmt.Errorf("close group activity response: %w", closeErr))
		}
	}()
	return decodeGroupSandboxActivity(response)
}

func (a groupSandboxActivity) runtime(ctx context.Context, environmentID string) (sandbox.Status, error) {
	handles, err := a.provider.List(ctx)
	if err != nil {
		return sandbox.Status{}, fmt.Errorf("list group activity runtimes: %w", err)
	}
	var found *sandbox.Handle
	for _, handle := range handles {
		if handle.TaskID != environmentID {
			continue
		}
		if found != nil {
			return sandbox.Status{}, errors.New("ambiguous group activity runtime")
		}
		copy := handle
		found = &copy
	}
	if found == nil {
		return sandbox.Status{}, errors.New("group activity runtime not found")
	}
	status, err := a.provider.Get(ctx, *found)
	if err != nil {
		return sandbox.Status{}, fmt.Errorf("get group activity runtime: %w", err)
	}
	return status, nil
}

func decodeGroupSandboxActivity(response *http.Response) (bool, error) {
	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("group activity unavailable: HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil {
		return false, err
	}
	if len(data) > 4096 {
		return false, errors.New("group activity response too large")
	}
	var value struct {
		Active         *bool     `json:"active"`
		LastActivityAt time.Time `json:"lastActivityAt"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return false, fmt.Errorf("decode group activity: %w", err)
	}
	if value.Active == nil || value.LastActivityAt.IsZero() {
		return false, errors.New("incomplete group activity observation")
	}
	return *value.Active, nil
}

var _ group.Activity = groupSandboxActivity{}
