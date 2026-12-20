package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// AttemptGate 签发绑定执行身份和代次的短期凭据，复用平台 Sandbox 签名密钥。
// URL 仅由部署配置提供；令牌不能用来读取环境、模型凭据或业务数据。
type AttemptGate struct {
	Key []byte
	URL string
	Now func() time.Time
}

type attemptClaim struct {
	Workspace  string `json:"workspace"`
	RunID      string `json:"run"`
	Digest     string `json:"digest"`
	Generation uint64 `json:"generation"`
	CommandID  string `json:"command,omitempty"`
	Expires    int64  `json:"expires"`
}

func (g *AttemptGate) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *AttemptGate) signature(body string) []byte {
	mac := hmac.New(sha256.New, g.Key)
	mac.Write([]byte("automation-attempt-v1\x00" + body))
	return mac.Sum(nil)
}

func (s *Service) signAttempts(run automation.Run, command string, generation uint64) (*automation.AttemptAuthorization, error) {
	g := s.Gate
	if g == nil || len(g.Key) < 32 || g.URL == "" {
		return nil, ErrUnavailable
	}
	claim := attemptClaim{Workspace: run.WorkspaceID, RunID: run.ID, Digest: run.Digest, Generation: generation, CommandID: command, Expires: g.now().Add(24 * time.Hour).Unix()}
	raw, err := json.Marshal(claim)
	if err != nil {
		return nil, err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	token := body + "." + base64.RawURLEncoding.EncodeToString(g.signature(body))
	return &automation.AttemptAuthorization{URL: g.URL, Token: automation.Secret(token)}, nil
}

func (g *AttemptGate) parse(token string) (attemptClaim, error) {
	var claim attemptClaim
	if g == nil || len(g.Key) < 32 || len(token) > 4096 {
		return claim, ErrForbidden
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return claim, ErrForbidden
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(signature, g.signature(parts[0])) {
		return claim, ErrForbidden
	}
	return decodeAttemptClaim(parts[0], g.now())
}

func decodeAttemptClaim(body string, now time.Time) (attemptClaim, error) {
	var claim attemptClaim
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || json.Unmarshal(raw, &claim) != nil || claim.Expires <= now.Unix() || claim.Generation == 0 {
		return claim, ErrForbidden
	}
	return claim, nil
}

// AuthorizeAttempt 每次实际调用前复核当前执行主体、Hub 授权、冻结计划和恢复意图。
// 授权响应仅对这次派发有效；已经开始的外部副作用不能由撤权回滚。
func (s *Service) AuthorizeAttempt(ctx context.Context, token string, check automation.AttemptAuthorizationCheck) error {
	claim, err := s.Gate.parse(token)
	if err != nil {
		return err
	}
	run, err := s.Store.GetRun(ctx, claim.Workspace, claim.RunID)
	if err != nil {
		return err
	}
	if run.Digest != claim.Digest || check.Digest != claim.Digest || check.RunID != claim.RunID {
		return ErrConflict
	}
	if err = s.checkAttemptGeneration(ctx, run, claim); err != nil {
		return err
	}
	revision, err := s.revisionFor(ctx, run)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(revision.Definition.Graph.WorkNodes, func(node automation.Node) bool { return node.ID == check.NodeID }) {
		return ErrNotFound
	}
	return s.checkFrozenPlan(ctx, claim.Workspace, run, revision)
}

func (s *Service) checkAttemptGeneration(ctx context.Context, run automation.Run, claim attemptClaim) error {
	if runGeneration(run) == claim.Generation && slices.Contains([]string{"queued", "running"}, run.Status) {
		return s.checkCurrentAttempt(ctx, run, claim)
	}
	if claim.CommandID == "" || s.Recoveries == nil || runGeneration(run)+1 != claim.Generation {
		return ErrConflict
	}
	if !slices.Contains([]string{"failed", "waiting", "canceled"}, run.Status) {
		return ErrConflict
	}
	return s.checkRecoveryAttempt(ctx, run, claim)
}

func (s *Service) checkCurrentAttempt(ctx context.Context, run automation.Run, claim attemptClaim) error {
	if s.Recoveries == nil {
		return nil
	}
	active, err := s.Recoveries.Active(ctx, recovery.Key{WorkspaceID: run.WorkspaceID, Kind: agentsRecoveryKind, RunID: run.ID})
	if err != nil {
		return err
	}
	if active && claim.CommandID == "" {
		return ErrConflict
	}
	return nil
}

func (s *Service) checkRecoveryAttempt(ctx context.Context, run automation.Run, claim attemptClaim) error {
	c, err := s.Recoveries.Get(ctx, recovery.Key{WorkspaceID: run.WorkspaceID, Kind: agentsRecoveryKind, RunID: run.ID, CommandID: claim.CommandID})
	if err != nil {
		return ErrConflict
	}
	if c.Status != "pending" || c.ExpectedGeneration+1 != claim.Generation {
		return ErrConflict
	}
	_, err = s.writablePrincipal(ctx, c.ActorID, run.WorkspaceID)
	return err
}
