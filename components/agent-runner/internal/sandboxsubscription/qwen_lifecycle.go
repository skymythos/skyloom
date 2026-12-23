package sandboxsubscription

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (q *Qwen) Start(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	w, err := q.lock(owner)
	if err != nil {
		return state("unavailable"), err
	}
	defer w.Unlock()
	id, err := w.generation()
	if err != nil {
		return state("failed"), err
	}
	if id != "" {
		s, done, err := q.prepareExisting(ctx, w, id)
		if done {
			return s, err
		}
	}
	return q.startNew(ctx, w)
}

func (q *Qwen) prepareExisting(ctx context.Context, w *qwenAccount, id string) (agentbotv1.SubscriptionStatus, bool, error) {
	s, err := q.status(ctx, w, id)
	if err != nil || s.State == "pending" || s.State == "connected" || s.State == "unavailable" {
		return s, true, err
	}
	// Revoke the old profile before discarding its credentials.
	if _, err = q.logout(ctx, w, id); err != nil {
		return state("failed"), true, err
	}
	return state(""), false, nil
}

func qwenAvailable() bool {
	_, err := os.Stat("/usr/local/bin/qwen")
	return err == nil
}

func (q *Qwen) startNew(ctx context.Context, w *qwenAccount) (agentbotv1.SubscriptionStatus, error) {
	var err error
	var id string
	if !q.available() {
		return state("unavailable"), nil
	}
	id, err = w.newProfile()
	if err != nil {
		return state("failed"), err
	}
	d, err := q.daemon(ctx, w, id)
	if err != nil {
		return state("unavailable"), err
	}
	var f qwenFlow
	if err = d.request(ctx, "POST", "/auth/subscription/flows?paywallScene=cli", &f); err != nil {
		return state("failed"), err
	}
	if !flowPattern.MatchString(f.ID) || f.Status != "waiting" {
		return state("failed"), errQwenDaemon
	}
	w.flow = f.ID
	return q.status(ctx, w, id)
}

// Cancel stops the outstanding device flow without revoking an account that
// completed before the cancellation reached the native daemon.
func (q *Qwen) Cancel(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	w, err := q.lock(owner)
	if err != nil {
		return state("unavailable"), err
	}
	defer w.Unlock()
	id, err := w.generation()
	if err != nil || id == "" {
		return state("signed_out"), err
	}
	if w.flow == "" {
		return q.status(ctx, w, id)
	}
	daemon, err := q.daemon(ctx, w, id)
	if err != nil {
		return state("unavailable"), err
	}
	if err = daemon.request(ctx, "DELETE", "/auth/subscription/flows/"+w.flow, nil); err != nil && !isQwenHTTPStatus(err, 404) {
		return state("failed"), err
	}
	w.flow = ""
	return q.accountStatus(ctx, daemon, id)
}

func (q *Qwen) Logout(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	w, err := q.lock(owner)
	if err != nil {
		return state("unavailable"), err
	}
	defer w.Unlock()
	id, err := w.generation()
	if err != nil {
		return state("failed"), err
	}
	if id == "" {
		return state("signed_out"), nil
	}
	return q.logout(ctx, w, id)
}

func (q *Qwen) logout(ctx context.Context, w *qwenAccount, id string) (agentbotv1.SubscriptionStatus, error) {
	d, err := q.daemon(ctx, w, id)
	if err != nil {
		return state("unavailable"), err
	}
	// The official revoke endpoint also cancels any still-pending flows.
	if err = d.request(ctx, "POST", "/auth/subscription/revoke", nil); err != nil {
		return state("failed"), err
	}
	w.stop()
	if err = os.Remove(filepath.Join(w.dir, "current")); err != nil {
		return state("failed"), errQwenDaemon
	}
	if err = os.RemoveAll(filepath.Join(w.dir, id)); err != nil {
		return state("failed"), errQwenDaemon
	}
	return state("signed_out"), nil
}

func (q *Qwen) Environment(ctx context.Context, owner, revision, model string) ([]string, error) {
	w, err := q.lock(owner)
	if err != nil {
		return nil, err
	}
	defer w.Unlock()
	id, err := w.generation()
	if err != nil || id == "" {
		return nil, errQwenDaemon
	}
	s, err := q.status(ctx, w, id)
	if err != nil || s.State != "connected" || s.Revision != revision || !slices.ContainsFunc(s.Models, func(m agentbotv1.SubscriptionModel) bool { return m.ID == model }) {
		return nil, errors.New("Qwen subscription selection is unavailable")
	}
	return []string{"QWEN_HOME=" + filepath.Join(w.dir, id, "qwen")}, nil
}
