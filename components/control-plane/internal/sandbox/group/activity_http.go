package group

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

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

type HTTPActivityConfig struct {
	Provider       sandbox.Provider
	Load           func(context.Context, string) (Record, error)
	Client         *http.Client
	Port           int32
	DaemonTokenKey []byte
}

type httpActivity struct {
	cfg HTTPActivityConfig
}

func NewHTTPActivity(cfg HTTPActivityConfig) Activity {
	return httpActivity{cfg: cfg}
}

func (a httpActivity) ActiveExecutions(ctx context.Context, groupID, environmentID string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if a.cfg.Provider == nil || a.cfg.Load == nil || groupID == "" || environmentID == "" {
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

func (a httpActivity) identityRecord(ctx context.Context, groupID, environmentID string) (Record, error) {
	record, err := a.cfg.Load(ctx, groupID)
	if err != nil {
		return Record{}, fmt.Errorf("load group activity identity: %w", err)
	}
	if record.GroupChatID != groupID || record.EnvironmentID != environmentID || record.Generation == 0 {
		return Record{}, errors.New("group activity identity mismatch")
	}
	return record, nil
}

func (a httpActivity) observe(ctx context.Context, record Record, podIP string) (active bool, err error) {
	port := a.cfg.Port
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
	if tok := sandboxtoken.DeriveDaemonToken(a.cfg.DaemonTokenKey, "group", record.EnvironmentID, max(record.Generation, 1)); tok != "" {
		request.Header.Set("Authorization", "Bearer "+tok)
	}
	client := http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	if a.cfg.Client != nil {
		client = *a.cfg.Client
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
	return DecodeActivityResponse(response)
}

func (a httpActivity) runtime(ctx context.Context, environmentID string) (sandbox.Status, error) {
	handles, err := a.cfg.Provider.List(ctx)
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
	status, err := a.cfg.Provider.Get(ctx, *found)
	if err != nil {
		return sandbox.Status{}, fmt.Errorf("get group activity runtime: %w", err)
	}
	return status, nil
}

func DecodeActivityResponse(response *http.Response) (bool, error) {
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
