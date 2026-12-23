package developmentenvironment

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

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// RuntimeActivity is an observation of execution and live connections in the
// current Runner. It is not an acquired lease or a persisted reference count.
type RuntimeActivity struct {
	Active           bool      `json:"active"`
	LastActivityAt   time.Time `json:"lastActivityAt"`
	ActiveReasons    []string  `json:"activeReasons,omitempty"`
	UserProcessCount int       `json:"userProcessCount,omitempty"`
}

type RuntimeActivityObserver interface {
	Observe(context.Context, Environment) (RuntimeActivity, error)
}

type httpRuntimeActivityObserver struct{ client *http.Client }

func newHTTPRuntimeActivityObserver() RuntimeActivityObserver {
	return &httpRuntimeActivityObserver{client: safehttp.NewDirect(5 * time.Second)}
}

func (observer *httpRuntimeActivityObserver) Observe(ctx context.Context, environment Environment) (RuntimeActivity, error) {
	var empty RuntimeActivity
	if environment.OwnerID == "" || environment.Generation == 0 || net.ParseIP(environment.PodIP) == nil {
		return empty, errors.New("runtime activity endpoint is unavailable")
	}
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(environment.PodIP, strconv.Itoa(int(managedServicePortFromEnvironment(environment, "workspace-api")))), Path: "/internal/v1/runtime-activity"}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return empty, err
	}
	request.Header.Set("X-Forwarded-User", environment.OwnerID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(environment.Generation, 10))
	response, err := observer.client.Do(request)
	if err != nil {
		return empty, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return empty, fmt.Errorf("runtime activity unavailable: HTTP %d", response.StatusCode)
	}
	var result struct {
		Active           *bool     `json:"active"`
		LastActivityAt   time.Time `json:"lastActivityAt"`
		ActiveReasons    []string  `json:"activeReasons"`
		UserProcessCount int       `json:"userProcessCount"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 16384)).Decode(&result); err != nil {
		return empty, err
	}
	if result.Active == nil || result.LastActivityAt.IsZero() {
		return empty, errors.New("runtime activity observation is incomplete")
	}
	return RuntimeActivity{
		Active:           *result.Active,
		LastActivityAt:   result.LastActivityAt,
		ActiveReasons:    result.ActiveReasons,
		UserProcessCount: result.UserProcessCount,
	}, nil
}
