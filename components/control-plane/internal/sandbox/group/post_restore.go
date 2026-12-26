package group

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
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const postRestorePath = "/internal/v1/lifecycle/post-restore"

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
		return errors.New("group post-restore endpoint is unavailable")
	}
	if req.RestoreEpoch == 0 {
		return errors.New("group post-restore epoch must be positive")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode group post-restore request: %w", err)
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
		return fmt.Errorf("group post-restore rejected: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) hibernateOrStop(ctx context.Context, r *Record) error {
	if hibernatable, ok := s.cfg.Provider.(sandbox.HibernatableProvider); ok && hibernatable.HibernationCapability(ctx, r.Handle).SupportsMemoryCheckpoint {
		if err := hibernatable.Hibernate(ctx, r.Handle); err != nil {
			return err
		}
		r.Hibernated = true
		return nil
	}
	r.Hibernated = false
	return s.lifecycle.Stop(ctx, r.Handle)
}

func (s *Service) wakeOrStart(ctx context.Context, r *Record) (bool, error) {
	if r.Hibernated {
		if hibernatable, ok := s.cfg.Provider.(sandbox.HibernatableProvider); ok && hibernatable.HibernationCapability(ctx, r.Handle).SupportsMemoryCheckpoint {
			err := hibernatable.Wake(ctx, r.Handle)
			if err == nil {
				return true, nil
			}
			if !errors.Is(err, sandbox.ErrCheckpointIncompatible) {
				return false, err
			}
			r.Hibernated = false
		}
	}
	if err := s.lifecycle.Start(ctx, r.Handle); err != nil {
		return false, err
	}
	r.Hibernated = false
	return false, nil
}

func (s *Service) notifyPostRestore(ctx context.Context, r Record, status sandbox.Status) error {
	if s.cfg.PostRestore == nil || status.PodIP == "" || r.RestoreEpoch == 0 {
		return nil
	}
	generation := r.Generation
	if status.ObservedGeneration > 0 {
		generation = status.ObservedGeneration
	}
	if generation == 0 {
		generation = 1
	}
	return s.cfg.PostRestore.NotifyPostRestore(ctx, PostRestoreTarget{
		OwnerID:     r.GroupChatID,
		Generation:  generation,
		PodIP:       status.PodIP,
		Port:        s.cfg.Runtime.WorkspaceAPIPort,
		BearerToken: s.daemonToken(r),
	}, PostRestoreRequest{RestoreEpoch: r.RestoreEpoch})
}
