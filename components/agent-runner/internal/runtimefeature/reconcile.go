package runtimefeature

import (
	"context"
	"errors"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

func (m *Manager) loop(ctx context.Context) {
	defer close(m.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			m.mu.Lock()
			job, stop := context.WithCancel(ctx)
			m.jobStop = stop
			current := m.journal
			m.mu.Unlock()
			m.reconcile(job, current)
			stop()
		}
	}
}

func (m *Manager) reconcile(ctx context.Context, current journal) {
	revision := current.Status.Revision
	switch current.Desired {
	case "absent":
		if err := m.driver.Uninstall(); err != nil {
			m.failed(revision, "uninstall_failed")
			return
		}
		m.publish(revision, func(s *contract.Status) {
			s.State, s.Installed = "not_installed", false
			// 清理只删除可写下载缓存；镜像预装制品仍可用，下一次可直接启动。
			if m.driver.Installed() {
				s.State, s.Installed = "stopped", true
			}
			s.DownloadedBytes, s.TotalBytes = 0, 0
		})
	case "stopped":
		m.publish(revision, func(s *contract.Status) {
			s.Installed, s.State = m.driver.Installed(), "stopped"
			if !s.Installed {
				s.State = "not_installed"
			}
		})
	case "running":
		m.run(ctx, revision, current.Status.Mode, current.DownloadAllowed)
	}
}

func (m *Manager) run(ctx context.Context, revision uint64, mode string, downloadAllowed bool) {
	if !m.driver.Installed() {
		if !downloadAllowed {
			m.failed(revision, "installation_missing")
			return
		}
		if !m.publish(revision, func(s *contract.Status) { s.State = "downloading"; s.DownloadedBytes, s.TotalBytes = 0, 0 }) {
			return
		}
		err := m.driver.Install(ctx, func(downloaded, total int64) {
			m.publish(revision, func(s *contract.Status) { s.DownloadedBytes, s.TotalBytes = downloaded, total })
		})
		if err != nil {
			if ctx.Err() == nil {
				m.failed(revision, "installation_failed")
			}
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if !m.update(revision, func(j *journal) {
		j.Status.State, j.Status.Installed = "starting", true
		j.DownloadAllowed = false
	}) {
		return
	}
	err := m.driver.Run(ctx, contract.NormalizeMode(mode), func() { m.publish(revision, func(s *contract.Status) { s.State = "running" }) })
	if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
		m.failed(revision, "browser_exited")
	}
}

// publish 用命令版本隔离迟到的下载回调；旧 enable 完成不能覆盖后续停止意图。
func (m *Manager) publish(revision uint64, apply func(*contract.Status)) bool {
	return m.update(revision, func(j *journal) { apply(&j.Status) })
}

func (m *Manager) update(revision uint64, apply func(*journal)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || revision != m.journal.Status.Revision || m.storeErr != nil {
		return false
	}
	next := m.journal
	apply(&next)
	next.Status.UpdatedAt = time.Now().UTC()
	if err := saveJournal(m.path, next); err != nil {
		m.storeErr = err
		if m.jobStop != nil {
			m.jobStop()
		}
		return false
	}
	m.journal = next
	return true
}

func (m *Manager) failed(revision uint64, code string) {
	m.publish(revision, func(s *contract.Status) { s.State, s.ErrorCode, s.Installed = "failed", code, m.driver.Installed() })
}
