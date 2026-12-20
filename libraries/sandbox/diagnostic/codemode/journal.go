package codemode

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"
)

// Journal 将已受理源码与终态保存在临时 Agent home 之外。
// 本地受理不等于控制面 ACK；Sandbox 删除仍可能丢失待传记录。
type Journal struct {
	root *os.Root
	// Redact 由诊断宿主提供；写盘前净化正文，源码命中凭据时拒绝执行。
	Redact func(string) string
	// RequireACK 在生产诊断中启用：控制面持久受理源码后才能启动 Node。
	RequireACK bool
}

type Record struct {
	Version       int       `json:"version"`
	ID            string    `json:"id"`
	Identity      string    `json:"identity"`
	RuntimeDigest string    `json:"runtimeDigest"`
	SDKVersion    string    `json:"sdkVersion"`
	AcceptedAt    time.Time `json:"acceptedAt"`
	State         string    `json:"state"`
	Request       Request   `json:"request"`
	Execution     *Result   `json:"execution,omitempty"`
}

func NewJournal(path string) (*Journal, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &Journal{root: root}, nil
}

func (j *Journal) Close() error { return j.root.Close() }

// Execute 在启动 Node 前持久受理源码，成功返回前持久保存终态证据。
// 上传重试须读取 Record，不得重新 Execute 来补造丢失的执行证据。
func (j *Journal) Execute(ctx context.Context, identity string, runner Runner, request Request, tools Tools) (string, Result, error) {
	if err := j.validate(identity, runner, request, tools); err != nil {
		return "", Result{}, err
	}
	records, err := j.ListRecords()
	if err != nil {
		return "", Result{}, err
	}
	if len(records) >= 256 {
		return "", Result{}, errors.New("diagnostic journal capacity exceeded")
	}
	id, err := executionID()
	if err != nil {
		return "", Result{}, err
	}
	record := Record{Version: 1, ID: id, Identity: identity, RuntimeDigest: Digest(runtimeSource), SDKVersion: "1", AcceptedAt: time.Now().UTC(), State: "accepted", Request: request}
	if err = j.save(record); err != nil {
		return "", Result{}, err
	}
	if err = j.savePhase(record, "accepted"); err != nil {
		return id, Result{}, err
	}
	if j.RequireACK {
		if err = j.WaitACK(ctx, id, "accepted"); err != nil {
			return id, Result{Status: "interrupted", ErrorCode: "collection_unavailable", SourceCode: request.Code, SourceDigest: Digest(request.Code)}, err
		}
	}
	ctx = context.WithValue(ctx, executionContextKey{}, id)
	result, runErr := runner.Execute(ctx, request, tools)
	if runErr != nil {
		result = Result{Status: "failed", ErrorCode: "startup_failed", SourceCode: request.Code, SourceDigest: Digest(request.Code), StartedAt: record.AcceptedAt, FinishedAt: time.Now().UTC()}
	}
	return j.finishExecution(ctx, record, result, runErr)
}

func (j *Journal) finishExecution(ctx context.Context, record Record, result Result, runErr error) (string, Result, error) {
	id := record.ID
	var err error
	result, err = redactResult(result, j.Redact)
	if err != nil {
		return id, Result{}, err
	}
	record.State, record.Execution = result.Status, &result
	if err = j.save(record); err != nil {
		return id, Result{}, err
	}
	if err = j.savePhase(record, "terminal"); err != nil {
		return id, Result{}, err
	}
	if j.RequireACK {
		// 取消后只给持久采集留短时窗口；Node 与业务查询已经退出，不能借此继续查询。
		collectCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err = j.WaitACK(collectCtx, id, "terminal"); err != nil {
			return id, result, errors.Join(runErr, err)
		}
		result.Collected = true
	}
	return id, result, runErr
}

func (j *Journal) validate(identity string, runner Runner, request Request, tools Tools) error {
	budget := runner.Budget
	if budget == (Budget{}) {
		budget = DefaultBudget()
	}
	if err := validate(request, tools, budget); err != nil {
		return err
	}
	if identity == "" || len(identity) > 8192 {
		return errors.New("invalid diagnostic execution identity")
	}
	if j.Redact != nil && (j.Redact(request.Code) != request.Code || j.Redact(string(request.Input)) != string(request.Input)) {
		return errors.New("diagnostic program contains protected content")
	}
	return nil
}

func (j *Journal) Record(id string) (Record, error) {
	if !validExecutionID(id) {
		return Record{}, errors.New("invalid diagnostic execution ID")
	}
	file, err := j.root.Open(id + ".json")
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, (4<<20)+1))
	if err != nil {
		return Record{}, err
	}
	var record Record
	if len(raw) > 4<<20 || json.Unmarshal(raw, &record) != nil || record.ID != id {
		return Record{}, errors.New("invalid diagnostic execution record")
	}
	return record, nil
}

func (j *Journal) save(record Record) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(raw) > 4<<20 {
		return errors.New("diagnostic execution record exceeds limit")
	}
	return j.saveBytes(record.ID+".json", raw)
}

func (j *Journal) saveBytes(destination string, raw []byte) error {
	suffix, err := executionID()
	if err != nil {
		return err
	}
	name := destination + "." + suffix + ".tmp"
	file, err := j.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = j.root.Remove(name) }()
	_, writeErr := file.Write(raw)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if err = errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if err = j.root.Rename(name, destination); err != nil {
		return err
	}
	directory, err := j.root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	return directory.Sync()
}

func executionID() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

func validExecutionID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
