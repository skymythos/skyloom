// Package runtimefeature 拥有可选浏览器的持久意图、下载和进程生命周期。
package runtimefeature

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

var (
	ErrInvalid      = errors.New("invalid runtime feature command")
	ErrConflict     = errors.New("runtime feature revision conflict")
	ErrNotInstalled = errors.New("runtime feature is not installed")
	ErrClosed       = errors.New("runtime feature manager closed")
)

// Driver 把固定版本安装和受监督运行封装为两步；Run 在进程退出后才返回，mode 只在运行期生效。
type Driver interface {
	Version() string
	Installed() bool
	Install(context.Context, func(int64, int64)) error
	Run(context.Context, string, func()) error
	Uninstall() error
}

type operation struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

type journal struct {
	Status          contract.Status `json:"status"`
	Desired         string          `json:"desired"`
	Operations      []operation     `json:"operations"`
	DownloadAllowed bool            `json:"downloadAllowed,omitempty"`
}

// Manager 仅在显式 enable 后下载。Close 取消并等待所有任务，停止不删除缓存。
type Manager struct {
	mu        sync.Mutex
	journal   journal
	path      string
	driver    Driver
	wake      chan struct{}
	done      chan struct{}
	cancel    context.CancelFunc
	jobStop   context.CancelFunc
	closed    bool
	storeErr  error
	lock      *os.File
	closeOnce sync.Once
}

// Open 恢复安装事实。中断的下载标为失败，只有用户重试才再次联网；缓存完整的运行意图可恢复。
func Open(parent context.Context, root string, driver Driver) (*Manager, error) {
	if driver == nil || !filepath.IsAbs(root) {
		return nil, ErrInvalid
	}
	m := &Manager{path: filepath.Join(root, "state.json"), driver: driver, wake: make(chan struct{}, 1), done: make(chan struct{})}
	if err := m.acquire(root); err != nil {
		return nil, err
	}
	if err := m.restore(); err != nil {
		_ = m.lock.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	m.cancel = cancel
	go safego.Run("runtimefeature.loop", func() { m.loop(ctx) })
	if m.journal.Desired == "running" && m.journal.Status.Installed {
		m.wake <- struct{}{}
	}
	return m, nil
}

func (m *Manager) Status() (contract.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.journal.Status
	if status.State == "not_installed" && m.driver.Installed() {
		status.Installed = true
		status.State = "stopped"
	}
	return m.withDownloadCache(status), m.storeErr
}

func (m *Manager) withDownloadCache(status contract.Status) contract.Status {
	if driver, ok := m.driver.(interface{ DownloadCachePresent() bool }); ok {
		present := driver.DownloadCachePresent()
		status.DownloadCachePresent = &present
	}
	return status
}

// Apply 先落盘再受理；同操作重试只查询当前事实，不会把后续 stop 撤销成旧 enable。
func (m *Manager) Apply(input contract.Command) (contract.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.validateCommand(input); err != nil {
		return contract.Status{}, err
	}
	if result, found, err := m.replay(input); found || err != nil {
		return result, err
	}
	if err := m.validateRevision(input); err != nil {
		return contract.Status{}, err
	}
	if input.Action == "uninstall" {
		if cache, ok := m.driver.(interface{ CheckUnused() error }); ok {
			if err := cache.CheckUnused(); err != nil {
				return contract.Status{}, err
			}
		}
	}
	if m.alreadyRequested(input) {
		return m.recordNoop(input)
	}
	next := m.commandJournal(input)
	if err := saveJournal(m.path, next); err != nil {
		return contract.Status{}, err
	}
	m.journal = next
	if m.jobStop != nil {
		m.jobStop()
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return m.withDownloadCache(next.Status), nil
}

func (m *Manager) alreadyRequested(input contract.Command) bool {
	state := m.journal.Status.State
	if input.Action == "uninstall" {
		return state == "uninstalling"
	}
	desired := map[string]string{"enable": "running", "start": "running", "stop": "stopped"}[input.Action]
	if m.journal.Desired != desired || state == "failed" {
		return false
	}
	// 运行意图相同但显式请求另一模式时，必须重启浏览器让新显示模式生效。
	if (input.Action == "enable" || input.Action == "start") && input.Mode != "" && input.Mode != m.journal.Status.Mode {
		return false
	}
	return true
}

func (m *Manager) validateRevision(input contract.Command) error {
	if input.ExpectedRevision != m.journal.Status.Revision {
		return ErrConflict
	}
	if input.Action == "start" && !m.driver.Installed() {
		return ErrNotInstalled
	}
	return nil
}

// recordNoop 记录新的操作 ID，但不取消现有任务或改变其版本；重复启动不会打断活动页面。
func (m *Manager) recordNoop(input contract.Command) (contract.Status, error) {
	next := m.journal
	next.Operations = appendOperation(next.Operations, input)
	if err := saveJournal(m.path, next); err != nil {
		return contract.Status{}, err
	}
	m.journal = next
	return m.withDownloadCache(next.Status), nil
}

func (m *Manager) replay(input contract.Command) (contract.Status, bool, error) {
	for _, item := range m.journal.Operations {
		if item.ID != input.OperationID {
			continue
		}
		if item.Action != input.Action {
			return contract.Status{}, true, ErrConflict
		}
		return m.withDownloadCache(m.journal.Status), true, nil
	}
	return contract.Status{}, false, nil
}

func (m *Manager) validateCommand(input contract.Command) error {
	if m.closed {
		return ErrClosed
	}
	if m.storeErr != nil {
		return m.storeErr
	}
	if !contract.ValidAction(input.Action) || !contract.ValidMode(input.Mode) || input.OperationID == "" || len(input.OperationID) > 128 {
		return ErrInvalid
	}
	// 停止与卸载不改变运行模式，携带模式说明调用方误解了命令边界。
	if input.Mode != "" && input.Action != "enable" && input.Action != "start" {
		return ErrInvalid
	}
	return nil
}

func (m *Manager) commandJournal(input contract.Command) journal {
	next := m.journal
	next.Operations = appendOperation(next.Operations, input)
	next.Status.Revision++
	next.Status.ErrorCode = ""
	next.Status.UpdatedAt = time.Now().UTC()
	next.DownloadAllowed = input.Action == "enable"
	switch input.Action {
	case "enable", "start":
		next.Desired, next.Status.State = "running", "starting"
		if input.Mode != "" {
			next.Status.Mode = input.Mode
		}
	case "stop":
		next.Desired, next.Status.State = "stopped", "stopping"
	case "uninstall":
		next.Desired, next.Status.State = "absent", "uninstalling"
	}
	return next
}

func appendOperation(operations []operation, input contract.Command) []operation {
	result := append(append([]operation(nil), operations...), operation{ID: input.OperationID, Action: input.Action})
	if len(result) > 32 {
		result = result[len(result)-32:]
	}
	return result
}

func (m *Manager) Close() {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.cancel()
		if m.jobStop != nil {
			m.jobStop()
		}
		m.mu.Unlock()
		<-m.done
		_ = m.lock.Close()
	})
}

func (m *Manager) acquire(root string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	file, err := openScopedFile(filepath.Join(root, "manager.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return err
	}
	m.lock = file
	return nil
}
