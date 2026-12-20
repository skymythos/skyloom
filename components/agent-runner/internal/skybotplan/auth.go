package skybotplan

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"golang.org/x/sys/unix"
)

const (
	issuer          = "https://auth.openai.com"
	planScope       = "chatgpt.tokens.use.direct"
	applicationName = "skybot_subscription"
	planResource    = "https://api.openai.com/v1"
)

// Authorization 管理本机 ChatGPT 订阅连接，凭据只保存在用户控制的目录内。
type Authorization struct {
	dir             string
	client          *http.Client
	customTransport http.RoundTripper
}

// AuthorizationStatus 表示本机保存的连接状态，不包含凭据。
type AuthorizationStatus struct {
	Connected bool `json:"connected"`
}

type authorizationRecord struct {
	HostID       string    `json:"host_id"`
	ClientID     string    `json:"client_id,omitempty"`
	Subject      string    `json:"subject,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	Scope        string    `json:"scope,omitempty"`
}

var errNotConnected = errors.New("ChatGPT subscription is not connected")

// NewAuthorization 准备仅当前用户可访问的本机凭据目录。
func NewAuthorization(stateDir string) (*Authorization, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("authorization directory must be absolute")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(stateDir)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 || int(stat.Uid) != os.Getuid() {
		return nil, errors.New("authorization directory must be private and owned by the current user")
	}
	return &Authorization{dir: stateDir, client: safehttp.NewDirect(20 * time.Second)}, nil
}

func randomValue() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func (a *Authorization) lock(ctx context.Context) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := filepath.Join(a.dir, "authorization.lock")
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Getuid() || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.Join(errors.New("authorization lock file is not private"), file.Close())
	}
	return waitForLock(ctx, file)
}

func waitForLock(ctx context.Context, file *os.File) (*os.File, error) {
	fd := int(file.Fd())
	for {
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(err, file.Close())
		}
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			if err := ctx.Err(); err != nil {
				unlock(file)
				return nil, err
			}
			return file, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return nil, errors.Join(err, file.Close())
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, errors.Join(ctx.Err(), file.Close())
		case <-timer.C:
		}
	}
}

func unlock(file *os.File) {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil {
		slog.Debug("释放订阅锁文件失败", "error", err)
	}
	if err := file.Close(); err != nil {
		slog.Debug("关闭订阅锁文件失败", "error", err)
	}
}

func (a *Authorization) read() (authorizationRecord, error) {
	path := filepath.Join(a.dir, "authorization.json")
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return authorizationRecord{}, nil
	}
	if err != nil {
		return authorizationRecord{}, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return authorizationRecord{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Getuid() || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 {
		return authorizationRecord{}, errors.New("authorization record is not a private regular file")
	}
	var record authorizationRecord
	if err := json.NewDecoder(file).Decode(&record); err != nil {
		return authorizationRecord{}, errors.New("authorization record is invalid")
	}
	return record, nil
}

func (a *Authorization) writeContext(ctx context.Context, record authorizationRecord) error {
	data, err := json.Marshal(map[string]any{"host_id": record.HostID, "client_id": record.ClientID, "subject": record.Subject, "access_token": record.AccessToken, "refresh_token": record.RefreshToken, "expires_at": record.ExpiresAt, "scope": record.Scope})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(a.dir, ".authorization-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(a.dir, "authorization.json")); err != nil {
		return err
	}
	dir, err := os.Open(a.dir)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}

func connected(record authorizationRecord) bool {
	return record.ClientID != "" && record.Subject != "" && record.AccessToken != "" && record.RefreshToken != "" && hasScope(record.Scope, planScope)
}

func hasScope(scope, value string) bool {
	return slices.Contains(strings.Fields(scope), value)
}

// Status 返回本地连接状态。
func (a *Authorization) Status() (AuthorizationStatus, error) {
	record, err := a.read()
	return AuthorizationStatus{Connected: connected(record)}, err
}

func tokenError(operation string, status int) error {
	return fmt.Errorf("ChatGPT %s failed (HTTP %d)", operation, status)
}
