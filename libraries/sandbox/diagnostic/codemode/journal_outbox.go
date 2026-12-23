package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// ErrAcknowledgmentPending 表示控制面尚未持久确认，不能将本地写盘报告为已采集。
var ErrAcknowledgmentPending = errors.New("diagnostic acknowledgment pending")

func validPhase(phase string) bool { return phase == "accepted" || phase == "terminal" }

func (j *Journal) savePhase(record Record, phase string) error {
	if !validExecutionID(record.ID) || !validPhase(phase) {
		return errors.New("invalid diagnostic artifact identity")
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(raw) > 4<<20 {
		return errors.New("diagnostic execution record exceeds limit")
	}
	return j.saveBytes(record.ID+"."+phase+".json", raw)
}

// Artifact 返回原始持久字节，重传不能通过重跑或重新编译生成替代证据。
func (j *Journal) Artifact(id, phase string) ([]byte, string, error) {
	if !validExecutionID(id) || !validPhase(phase) {
		return nil, "", errors.New("invalid diagnostic artifact identity")
	}
	raw, err := j.readBytes(id+"."+phase+".json", 4<<20)
	if errors.Is(err, os.ErrNotExist) {
		raw, err = j.recoverPhase(id, phase)
	}
	if err != nil {
		return nil, "", err
	}
	var record Record
	if json.Unmarshal(raw, &record) != nil || record.ID != id {
		return nil, "", errors.New("invalid diagnostic artifact record")
	}
	return raw, Digest(string(raw)), nil
}

func (j *Journal) recoverPhase(id, phase string) ([]byte, error) {
	// 主记录提交后、阶段快照提交前重启时，只复用已保存的同阶段事实。
	raw, err := j.readBytes(id+".json", 4<<20)
	if err != nil {
		return nil, err
	}
	var record Record
	if json.Unmarshal(raw, &record) != nil || record.ID != id {
		return nil, errors.New("invalid diagnostic journal record")
	}
	if !recordHasPhase(record, phase) {
		return nil, os.ErrNotExist
	}
	if err = j.saveBytes(id+"."+phase+".json", raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func recordHasPhase(record Record, phase string) bool {
	if phase == "accepted" {
		return record.State == "accepted" && record.Execution == nil
	}
	return phase == "terminal" && record.State != "accepted" && record.Execution != nil
}

func (j *Journal) readBytes(name string, limit int64) ([]byte, error) {
	file, err := j.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("diagnostic journal record exceeds limit")
	}
	return raw, nil
}

// Acknowledge 将已验证的持久回执写入独立 ACK 文件，相同摘要幂等，异摘要拒绝。
// 调用者必须先重新授权当前用户、资源两代次、delegation 与 context。
func (j *Journal) Acknowledge(id, phase, digest string) error {
	_, actual, err := j.Artifact(id, phase)
	if err != nil {
		return err
	}
	if digest != actual {
		return errors.New("diagnostic acknowledgment digest mismatch")
	}
	if phase == "terminal" {
		if err = j.acknowledged(id, "accepted"); err != nil {
			return err
		}
	}
	if err = j.acknowledged(id, phase); err == nil {
		return nil
	} else if !errors.Is(err, ErrAcknowledgmentPending) {
		return err
	}
	return j.saveBytes(id+"."+phase+".ack", []byte(digest))
}

func (j *Journal) acknowledged(id, phase string) error {
	raw, err := j.readBytes(id+"."+phase+".ack", 64)
	if errors.Is(err, os.ErrNotExist) {
		return ErrAcknowledgmentPending
	}
	if err != nil {
		return err
	}
	_, digest, err := j.Artifact(id, phase)
	if err != nil {
		return err
	}
	if string(raw) != digest {
		return errors.New("diagnostic acknowledgment digest mismatch")
	}
	return nil
}

// IsAcknowledged 只报告与当前不可变正文摘要匹配的持久 ACK。
func (j *Journal) IsAcknowledged(id, phase string) (bool, error) {
	if !validExecutionID(id) || !validPhase(phase) {
		return false, errors.New("invalid diagnostic artifact identity")
	}
	err := j.acknowledged(id, phase)
	if errors.Is(err, ErrAcknowledgmentPending) {
		return false, nil
	}
	return err == nil, err
}

// WaitACK 响应请求取消，轮询只读本地进度，不启动重传或重新执行。
func (j *Journal) WaitACK(ctx context.Context, id, phase string) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return errors.Join(ErrAcknowledgmentPending, err)
		}
		ok, err := j.IsAcknowledged(id, phase)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.Join(ErrAcknowledgmentPending, ctx.Err())
		case <-ticker.C:
		}
	}
}

// ListRecords 有界读取原始执行索引；范围授权由持有可信 Request 的 Provider 完成。
func (j *Journal) ListRecords() ([]Record, error) {
	directory, err := j.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	names, err := directory.Readdirnames(4097)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(names) > 4096 {
		return nil, errors.New("diagnostic journal capacity exceeded")
	}
	sort.Strings(names)
	records := make([]Record, 0)
	for _, name := range names {
		if len(name) != 37 || !strings.HasSuffix(name, ".json") || !validExecutionID(name[:32]) {
			continue
		}
		record, readErr := j.Record(name[:32])
		if readErr != nil {
			return nil, readErr
		}
		records = append(records, record)
	}
	return records, nil
}

// Prune 删除保留期限之外的完整执行文件，调用方须选择不短于治理要求的期限。
func (j *Journal) Prune(before time.Time) error {
	records, err := j.ListRecords()
	if err != nil {
		return err
	}
	for _, record := range records {
		if !record.AcceptedAt.Before(before) {
			continue
		}
		for _, suffix := range []string{".json", ".accepted.json", ".terminal.json", ".accepted.ack", ".terminal.ack"} {
			if err = j.root.Remove(record.ID + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
