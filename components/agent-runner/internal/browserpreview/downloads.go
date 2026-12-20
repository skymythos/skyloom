package browserpreview

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/coder/websocket"
)

// DownloadImporter 经既有文件写 API 导入完成的下载，必须在写事务中重新检查会话可写性。
type DownloadImporter func(context.Context, string, string, string, string, []byte) error

type downloadBinding struct{ workspace, conversation string }
type completedDownload struct {
	guid, name string
	binding    downloadBinding
}
type downloadSink struct {
	mu        sync.Mutex
	binding   downloadBinding
	pending   map[string]completedDownload
	directory string
	importer  DownloadImporter
	errors    atomic.Value
	jobs      chan completedDownload
	wait      sync.WaitGroup
}

// startDownloads 让 Chrome 只写独占临时区。完成事件经受限队列导入文件工作区，绝不直接写归档。
func startDownloads(ctx context.Context, endpoint, directory string, importer DownloadImporter) (*downloadSink, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	connection, err := dialBrowser(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	connection.SetReadLimit(2 << 20)
	client := &cdpSession{connection: connection}
	params := map[string]any{"behavior": "allowAndName", "downloadPath": directory, "eventsEnabled": true}
	if err = client.call(ctx, "Browser.setDownloadBehavior", params, "", nil); err != nil {
		_ = connection.CloseNow()
		return nil, err
	}
	sink := &downloadSink{directory: directory, importer: importer, pending: map[string]completedDownload{}, jobs: make(chan completedDownload, 16)}
	sink.errors.Store("")
	sink.wait.Add(2)
	go safego.Run("browserpreview.downloadsRead", func() { sink.read(ctx, connection) })
	go safego.Run("browserpreview.downloadsImport", func() { sink.importCompleted(ctx) })
	return sink, nil
}

func (s *downloadSink) bind(workspace, conversation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binding = downloadBinding{workspace, conversation}
}
func (s *downloadSink) errorCode() string { return s.errors.Load().(string) }
func (s *downloadSink) read(ctx context.Context, connection *websocket.Conn) {
	defer s.wait.Done()
	defer close(s.jobs)
	defer func() { _ = connection.CloseNow() }()
	for {
		_, raw, err := connection.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.errors.Store("download_events_disconnected")
			}
			return
		}
		if !s.event(ctx, raw) {
			return
		}
	}
}

var downloadGUID = regexp.MustCompile(`^[A-Za-z0-9-]{1,80}$`)

func (s *downloadSink) begin(guid, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !downloadGUID.MatchString(guid) || len(s.pending) >= 64 {
		s.errors.Store("download_capacity")
		return
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if !validFileName(name) || len(name) > 120 {
		name = "download"
	}
	s.pending[guid] = completedDownload{guid, "browser-" + guid + "-" + name, s.binding}
}
func (s *downloadSink) finish(guid, state string) (completedDownload, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.pending[guid]
	if !ok || state == "inProgress" {
		return completedDownload{}, false
	}
	delete(s.pending, guid)
	return job, state == "completed"
}
func (s *downloadSink) importCompleted(ctx context.Context) {
	defer s.wait.Done()
	for job := range s.jobs {
		err := s.importOne(ctx, job)
		if err != nil {
			s.errors.Store("download_import_failed")
		} else {
			s.errors.Store("")
		}
		_ = os.Remove(filepath.Join(s.directory, job.guid))
	}
}
func (s *downloadSink) importOne(ctx context.Context, job completedDownload) error {
	if s.importer == nil || job.binding.workspace == "" || job.binding.conversation == "" {
		return errors.New("download has no writable session binding")
	}
	content, err := s.readDownload(job.guid)
	if err != nil {
		return err
	}
	return s.importer(ctx, job.binding.workspace, job.binding.conversation, job.name, job.guid, content)
}

func (s *downloadSink) event(ctx context.Context, raw []byte) bool {
	var event struct {
		Method string `json:"method"`
		Params struct {
			GUID  string `json:"guid"`
			Name  string `json:"suggestedFilename"`
			State string `json:"state"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return true
	}
	if event.Method == "Browser.downloadWillBegin" {
		s.begin(event.Params.GUID, event.Params.Name)
		return true
	}
	if event.Method != "Browser.downloadProgress" {
		return true
	}
	job, ok := s.finish(event.Params.GUID, event.Params.State)
	if !ok {
		return true
	}
	select {
	case s.jobs <- job:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *downloadSink) readDownload(guid string) ([]byte, error) {
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(guid)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return nil, errors.New("download exceeds file workspace budget")
	}
	file, err := root.Open(guid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
	if err != nil {
		return nil, err
	}
	if len(content) > 8<<20 {
		return nil, errors.New("download exceeds file workspace budget")
	}
	return content, nil
}
