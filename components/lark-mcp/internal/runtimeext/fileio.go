package runtimeext

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/larksuite/cli/extension/fileio"
)

type ManagedFileIOProvider struct {
	Client *http.Client
}

func (p *ManagedFileIOProvider) Name() string {
	return "fusion-file-bridge"
}

func (p *ManagedFileIOProvider) ResolveFileIO(ctx context.Context) fileio.FileIO {
	callCtx, ok := CallContextFromContext(ctx)
	if !ok {
		return &bridgeFileIO{}
	}
	client := p.Client
	if client == nil {
		client = activeClient.Load()
	}
	if client == nil {
		client = safehttp.New(30 * time.Second)
	}
	return &bridgeFileIO{
		ctx:       ctx,
		bridgeURL: strings.TrimSpace(callCtx.FileBridgeURL),
		token:     strings.TrimSpace(callCtx.FileBridgeToken),
		shared:    callCtx.Shared,
		client:    client,
	}
}

type bridgeFileIO struct {
	ctx       context.Context
	bridgeURL string
	token     string
	shared    bool
	client    *http.Client
}

func (b *bridgeFileIO) Open(name string) (fileio.File, error) {
	ref, err := sanitizeFileRef(name)
	if err != nil {
		return nil, &fileio.PathValidationError{Err: err}
	}
	data, err := b.fetch(ref)
	if err != nil {
		return nil, err
	}
	return &memFile{Reader: bytes.NewReader(data)}, nil
}

func (b *bridgeFileIO) Stat(name string) (fileio.FileInfo, error) {
	ref, err := sanitizeFileRef(name)
	if err != nil {
		return nil, &fileio.PathValidationError{Err: err}
	}
	data, err := b.fetch(ref)
	if err != nil {
		return nil, err
	}
	return memFileInfo{size: int64(len(data))}, nil
}

func (b *bridgeFileIO) ResolvePath(target string) (string, error) {
	ref, err := sanitizeFileRef(target)
	if err != nil {
		return "", &fileio.PathValidationError{Err: err}
	}
	return ref, nil
}

func (b *bridgeFileIO) Save(target string, opts fileio.SaveOptions, body io.Reader) (fileio.SaveResult, error) {
	if b.shared {
		return nil, &fileio.WriteError{Err: errors.New("file write is forbidden in shared group mode")}
	}
	endpoint, err := b.validatedEndpoint(target)
	if err != nil {
		return nil, err
	}
	data, err := safeio.ReadAllLimit(body, fileBridgeMaxBytes)
	if err != nil {
		return nil, &fileio.WriteError{Err: err}
	}
	if err := b.uploadBytes(endpoint, opts.ContentType, data); err != nil {
		return nil, err
	}
	return memSaveResult{size: int64(len(data))}, nil
}

func (b *bridgeFileIO) validatedEndpoint(target string) (string, error) {
	ref, err := sanitizeFileRef(target)
	if err != nil {
		return "", &fileio.PathValidationError{Err: err}
	}
	if b.bridgeURL == "" || b.token == "" || b.client == nil || b.ctx == nil {
		return "", &fileio.WriteError{Err: errors.New("file bridge is unavailable for this call")}
	}
	endpoint, err := b.endpointForRef(ref)
	if err != nil {
		return "", &fileio.WriteError{Err: err}
	}
	return endpoint, nil
}

func (b *bridgeFileIO) uploadBytes(endpoint, contentType string, data []byte) error {
	req, err := http.NewRequestWithContext(b.ctx, http.MethodPut, endpoint, bytes.NewReader(data))
	if err != nil {
		return &fileio.WriteError{Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return &fileio.WriteError{Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &fileio.WriteError{Err: errors.New("file bridge rejected file write")}
	}
	return nil
}

func (b *bridgeFileIO) fetch(ref string) ([]byte, error) {
	if b.bridgeURL == "" || b.token == "" || b.client == nil || b.ctx == nil {
		return nil, &fileio.PathValidationError{Err: errors.New("file bridge is unavailable for this call")}
	}
	endpoint, err := b.endpointForRef(ref)
	if err != nil {
		return nil, &fileio.PathValidationError{Err: err}
	}
	req, err := http.NewRequestWithContext(b.ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := bridgeFetchStatusError(resp.StatusCode); err != nil {
		return nil, err
	}
	return safeio.ReadAllLimit(resp.Body, fileBridgeMaxBytes)
}

func bridgeFetchStatusError(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return os.ErrNotExist
	case http.StatusForbidden:
		return &fileio.PathValidationError{Err: fs.ErrPermission}
	default:
		return errors.New("file bridge read failed")
	}
}

func (b *bridgeFileIO) endpointForRef(ref string) (string, error) {
	u, err := url.Parse(b.bridgeURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("invalid file bridge URL")
	}
	q := u.Query()
	q.Set("ref", ref)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func sanitizeFileRef(raw string) (string, error) {
	trimmed, err := validateFileRefInput(raw)
	if err != nil {
		return "", err
	}
	for _, scheme := range []string{"sandbox://", "local://", "s3://"} {
		body, ok := strings.CutPrefix(trimmed, scheme)
		if !ok {
			continue
		}
		cleaned, cleanErr := sanitizeRelPath(body)
		if cleanErr != nil {
			return "", cleanErr
		}
		return scheme + cleaned, nil
	}
	if strings.Contains(trimmed, "://") {
		return "", errors.New("unsupported file scheme")
	}
	return sanitizeRelPath(trimmed)
}

func validateFileRefInput(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 1024 || strings.ContainsAny(trimmed, "\x00\r\n\\") {
		return "", errors.New("invalid file reference")
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "file://") {
		return "", errors.New("arbitrary URLs are forbidden")
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", errors.New("absolute host paths are forbidden")
	}
	return trimmed, nil
}

func sanitizeRelPath(rel string) (string, error) {
	if strings.TrimSpace(rel) == "" || strings.HasPrefix(rel, "/") {
		return "", errors.New("invalid relative file path")
	}
	cleaned := path.Clean("/" + rel)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || cleaned == "." || strings.Contains(rel, "..") {
		return "", errors.New("path traversal is forbidden")
	}
	return cleaned, nil
}

type memFile struct {
	*bytes.Reader
}

func (m *memFile) Close() error {
	return nil
}

type memFileInfo struct {
	size int64
}

func (m memFileInfo) Size() int64       { return m.size }
func (m memFileInfo) IsDir() bool       { return false }
func (m memFileInfo) Mode() fs.FileMode { return 0o444 }

type memSaveResult struct {
	size int64
}

func (r memSaveResult) Size() int64 { return r.size }
