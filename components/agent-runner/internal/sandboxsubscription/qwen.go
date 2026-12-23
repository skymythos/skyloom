// Package sandboxsubscription runs the official subscription client inside the owner's Sandbox.
package sandboxsubscription

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const qwenBinary = "/usr/local/bin/qwen"

type Qwen struct {
	root      string
	binary    string
	lifetime  context.Context
	available func() bool
	launch    func(context.Context, string) (*qwenDaemon, error)
	mu        sync.Mutex
	accounts  map[string]*qwenAccount
}

type qwenTerminalLauncher struct {
	qwen  *Qwen
	owner string
}

func (l qwenTerminalLauncher) Command() (terminalbroker.Command, error) {
	return l.qwen.terminalCommand(l.owner)
}

type qwenAccount struct {
	sync.Mutex
	dir    string
	daemon *qwenDaemon
	flow   string
	idle   *time.Timer
	closed bool
}

// NewQwen stores each Sandbox owner's official CLI profile beneath root. The
// caller verifies workspace access before passing the authenticated owner ID.
func NewQwen(ctx context.Context, root string) *Qwen {
	return &Qwen{root: root, binary: qwenBinary, lifetime: ctx, available: qwenAvailable, launch: startQwenDaemon, accounts: make(map[string]*qwenAccount)}
}

// Terminal 返回绑定当前所有者的 Qwen Code 原生交互终端启动器。
func (q *Qwen) Terminal(owner string) qwenTerminalLauncher {
	return qwenTerminalLauncher{qwen: q, owner: owner}
}

func (q *Qwen) terminalCommand(owner string) (terminalbroker.Command, error) {
	info, err := os.Stat(q.binary)
	if err != nil {
		return terminalbroker.Command{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return terminalbroker.Command{}, errQwenDaemon
	}
	home, qwenHome, err := q.terminalDirectories(owner)
	if err != nil {
		return terminalbroker.Command{}, err
	}
	return terminalbroker.Command{
		Path:                q.binary,
		Dir:                 "/workspace",
		Env:                 []string{"HOME=" + home, "QWEN_HOME=" + qwenHome, nativeTerminalPath, "LANG=C.UTF-8"},
		IsolatedEnvironment: true,
	}, nil
}

func (q *Qwen) terminalDirectories(owner string) (string, string, error) {
	w, err := q.lock(owner)
	if err != nil {
		return "", "", err
	}
	id, genErr := w.generation()
	dir := w.dir
	w.Unlock()
	if genErr != nil {
		return "", "", genErr
	}
	if id != "" {
		accountRoot := filepath.Join(dir, id)
		qwenDir, err := prepareNamedProfileDirectory(accountRoot, "qwen")
		if err != nil {
			return "", "", errQwenDaemon
		}
		return accountRoot, qwenDir, nil
	}
	return prepareNativeProfile(filepath.Join(q.root, "qwen-code"))
}

// Close terminates login daemons and cancels any outstanding official device flow.
func (q *Qwen) Close() {
	q.mu.Lock()

	all := q.accounts
	q.accounts = nil
	q.mu.Unlock()
	for _, w := range all {
		w.Lock()
		w.closed = true
		w.stop()
		w.Unlock()
	}
}

func (w *qwenAccount) stop() {
	if w.idle != nil {
		w.idle.Stop()
		w.idle = nil
	}
	if w.daemon != nil {
		w.daemon.close()
		w.daemon = nil
	}
	w.flow = ""
}

func state(name string) agentbotv1.SubscriptionStatus {
	return agentbotv1.SubscriptionStatus{Provider: agentbotv1.QwenSubscriptionProvider, State: name}
}

func (q *Qwen) lock(owner string) (*qwenAccount, error) {
	if !filepath.IsAbs(q.root) || strings.TrimSpace(owner) == "" || len(owner) > 1024 {
		return nil, errQwenDaemon
	}
	digest := sha256.Sum256([]byte(owner))
	q.mu.Lock()
	if q.accounts == nil {
		q.mu.Unlock()
		return nil, errQwenDaemon
	}
	w := q.accounts[owner]
	if w == nil {
		w = &qwenAccount{dir: filepath.Join(q.root, "qwen-subscriptions", hex.EncodeToString(digest[:]))}
		q.accounts[owner] = w
	}
	q.mu.Unlock()
	w.Lock()
	if w.closed {
		w.Unlock()
		return nil, errQwenDaemon
	}
	return w, nil
}

var generationPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
var flowPattern = regexp.MustCompile(`^[a-zA-Z0-9-]{1,80}$`)

func (w *qwenAccount) generation() (string, error) {
	file, err := os.Open(filepath.Join(w.dir, "current"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errQwenDaemon
	}
	defer func() { _ = file.Close() }()
	var buf [33]byte
	n, err := file.Read(buf[:])
	if err != nil || !generationPattern.Match(buf[:n]) {
		return "", errQwenDaemon
	}
	return string(buf[:n]), nil
}

func (w *qwenAccount) newProfile() (string, error) {
	id, err := randomID()
	if err != nil {
		return "", errQwenDaemon
	}
	if err = os.MkdirAll(filepath.Join(w.dir, id), 0700); err != nil {
		return "", errQwenDaemon
	}
	tmp := filepath.Join(w.dir, id+".next")
	if err = os.WriteFile(tmp, []byte(id), 0600); err != nil {
		return "", errQwenDaemon
	}
	defer func() { _ = os.Remove(tmp) }()
	if os.Rename(tmp, filepath.Join(w.dir, "current")) != nil {
		return "", errQwenDaemon
	}
	return id, nil
}

func (q *Qwen) daemon(ctx context.Context, w *qwenAccount, id string) (*qwenDaemon, error) {
	if w.daemon != nil {
		select {
		case <-w.daemon.done:
			w.stop()
		default:
		}
	}
	if w.daemon == nil {
		d, err := q.launchDaemon(w, id)
		if err != nil {
			return nil, err
		}
		if err := d.waitReady(ctx); err != nil {
			d.close()
			return nil, err
		}
		w.daemon = d
	}
	if w.idle != nil {
		w.idle.Stop()
	}
	// An abandoned browser no longer needs a resident daemon. On a later visit
	// the official client restores its own credentials from the same profile.
	var timer *time.Timer
	timer = time.AfterFunc(15*time.Minute, func() {
		w.Lock()
		defer w.Unlock()
		if w.idle == timer {
			w.stop()
		}
	})
	w.idle = timer
	return w.daemon, nil
}

func (q *Qwen) launchDaemon(w *qwenAccount, id string) (*qwenDaemon, error) {
	return q.launch(q.lifetime, filepath.Join(w.dir, id))
}

type qwenFlow struct{ ID, Status, AuthorizationURL string }

func (q *Qwen) Status(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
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
		if !q.available() {
			return state("unavailable"), nil
		}
		return state("signed_out"), nil
	}
	return q.status(ctx, w, id)
}

func (q *Qwen) status(ctx context.Context, w *qwenAccount, id string) (agentbotv1.SubscriptionStatus, error) {
	d, err := q.daemon(ctx, w, id)
	if err != nil {
		return state("unavailable"), err
	}
	if w.flow != "" {
		status, done, err := q.flowStatus(ctx, d, w)
		if done {
			return status, err
		}
	}
	return q.accountStatus(ctx, d, id)
}

func (q *Qwen) flowStatus(ctx context.Context, d *qwenDaemon, w *qwenAccount) (agentbotv1.SubscriptionStatus, bool, error) {
	var f qwenFlow
	err := d.request(ctx, "GET", "/auth/subscription/flows/"+w.flow, &f)
	if isQwenHTTPStatus(err, 404) {
		w.flow = ""
		return state(""), false, nil
	}
	if err != nil {
		return state("failed"), true, err
	}
	if f.ID != w.flow {
		return state("failed"), true, errQwenDaemon
	}
	switch f.Status {
	case "waiting":
		s, err := pendingQwenStatus(f.AuthorizationURL)
		return s, true, err
	case "ready":
		w.flow = ""
		return state(""), false, nil
	case "error":
		w.flow = ""
		return state("failed"), true, nil
	default:
		return state("failed"), true, errQwenDaemon
	}
}

func pendingQwenStatus(link string) (agentbotv1.SubscriptionStatus, error) {
	s := state("pending")
	s.AuthorizationURL = link
	if link != "" {
		u, err := url.Parse(link)
		if err != nil || u.Path != "/authorize" {
			return state("failed"), errQwenDaemon
		}
		params, err := url.ParseQuery(u.RawQuery)
		if err != nil || !validQwenParams(params) {
			return state("failed"), errQwenDaemon
		}
		s.UserCode = params.Get("user_code")
	}
	if s.Validate() != nil {
		return state("failed"), errQwenDaemon
	}
	return s, nil
}

func validQwenParams(params url.Values) bool {
	return len(params) == 4 && len(params["user_code"]) == 1 && params.Get("user_code") != "" &&
		slices.Equal(params["entry"], []string{"qwen_code"}) && slices.Equal(params["client"], []string{"cli"}) &&
		slices.Equal(params["paywallScene"], []string{"cli"})
}

func (q *Qwen) accountStatus(ctx context.Context, d *qwenDaemon, id string) (agentbotv1.SubscriptionStatus, error) {
	var err error
	var capability struct{ Enabled, SignedIn bool }
	if err = d.request(ctx, "GET", "/auth/subscription?paywallScene=cli", &capability); err != nil {
		return state("failed"), err
	}
	if !capability.Enabled {
		return state("unavailable"), nil
	}
	if !capability.SignedIn {
		return state("signed_out"), nil
	}

	return q.connectedStatus(ctx, d, id)
}

func (q *Qwen) connectedStatus(ctx context.Context, d *qwenDaemon, id string) (agentbotv1.SubscriptionStatus, error) {
	var err error
	var user struct {
		Subject string `json:"sub"`
		Plan    string `json:"member_type"`
	}
	if err = d.request(ctx, "POST", "/auth/subscription/userinfo", &user); err != nil {
		if qwenSignedOut(err) {
			return state("signed_out"), nil
		}
		return state("failed"), err
	}
	if user.Subject == "" || (!strings.EqualFold(user.Plan, "plus") && !strings.EqualFold(user.Plan, "pro")) {
		return state("failed"), nil
	}
	// This official operation checks membership and selects the first actual
	// subscription catalog model, with no changes to workspace settings.
	var selection struct{ ModelID string }
	if err = d.request(ctx, "POST", "/auth/subscription/model", &selection); err != nil {
		if qwenSignedOut(err) {
			return state("signed_out"), nil
		}
		return state("failed"), err
	}
	stamp := sha256.Sum256([]byte(id + "\x00" + user.Subject))
	s := state("connected")
	s.Revision = hex.EncodeToString(stamp[:])
	s.Models = []agentbotv1.SubscriptionModel{{ID: selection.ModelID, DisplayName: selection.ModelID}}
	if s.Validate() != nil {
		return state("failed"), errQwenDaemon
	}
	return s, nil
}

func qwenSignedOut(err error) bool {
	return errors.Is(err, errQwenExpired) || isQwenHTTPStatus(err, 401)
}
