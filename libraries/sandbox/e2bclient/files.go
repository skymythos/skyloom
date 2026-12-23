package e2bclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

// WriteFile streams content to envd POST /files?path=<remotePath>&username=<user>.
func (c *Client) WriteFile(ctx context.Context, target EnvdTarget, remotePath, username string, content io.Reader) error {
	cleanPath := strings.TrimSpace(remotePath)
	if cleanPath == "" || content == nil {
		return fmt.Errorf("%w: remotePath and content are required", ErrInvalidArgument)
	}
	base, err := c.resolveEnvdBaseURL(target)
	if err != nil {
		return err
	}
	endpoint := buildFilesURL(base, cleanPath, c.resolveEnvdUser(target, username))
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	writeErrCh := streamMultipartFileAsync(ctx, mw, pw, cleanPath, content)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
	if err != nil {
		return fmt.Errorf("e2bclient WriteFile: build request: %w", errors.Join(err, pw.CloseWithError(err)))
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	c.applyEnvdAuth(req, target)

	resp, doErr := c.dataClient.Do(req)
	if doErr != nil {
		closeErr := pr.Close()
		<-writeErrCh
		return fmt.Errorf("e2bclient WriteFile: %w", errors.Join(doErr, closeErr))
	}
	defer func() { _ = resp.Body.Close() }()

	if writeErr := <-writeErrCh; writeErr != nil {
		return fmt.Errorf("e2bclient WriteFile: stream body: %w", writeErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return readAPIError("WriteFile", resp)
	}
	drainResponseTail(resp.Body)
	return nil
}

// ReadFile downloads remotePath via envd GET /files?path=<remotePath>.
func (c *Client) ReadFile(ctx context.Context, target EnvdTarget, remotePath, username string) ([]byte, error) {
	rc, err := c.ReadFileStream(ctx, target, remotePath, username)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	limit := c.cfg.MaxReadFileBytes
	if limit <= 0 {
		limit = DefaultMaxReadFileBytes
	}
	return safeio.ReadAllLimit(rc, limit)
}

// ReadFileStream streams remotePath via envd GET /files?path=<remotePath> bounded by MaxReadFileBytes.
func (c *Client) ReadFileStream(ctx context.Context, target EnvdTarget, remotePath, username string) (io.ReadCloser, error) {
	cleanPath := strings.TrimSpace(remotePath)
	if cleanPath == "" {
		return nil, fmt.Errorf("%w: remotePath is required", ErrInvalidArgument)
	}
	base, err := c.resolveEnvdBaseURL(target)
	if err != nil {
		return nil, err
	}
	endpoint := buildFilesURL(base, cleanPath, c.resolveEnvdUser(target, username))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("e2bclient ReadFile: build request: %w", err)
	}
	c.applyEnvdAuth(req, target)

	resp, err := c.dataClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("e2bclient ReadFile: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() { _ = resp.Body.Close() }()
		return nil, readAPIError("ReadFile", resp)
	}
	limit := c.cfg.MaxReadFileBytes
	if limit <= 0 {
		limit = DefaultMaxReadFileBytes
	}
	return &boundedReadCloser{
		body:  resp.Body,
		limit: limit,
		path:  cleanPath,
	}, nil
}

type boundedReadCloser struct {
	body       io.ReadCloser
	limit      int64
	read       int64
	path       string
	overflowed bool
}

func (b *boundedReadCloser) Read(p []byte) (int, error) {
	if b.overflowed {
		return 0, fmt.Errorf("%w: remote file %q exceeds max read size (%d bytes)", ErrInvalidArgument, b.path, b.limit)
	}
	if len(p) == 0 {
		return 0, nil
	}
	allow := b.limit - b.read + 1
	buf := p
	if int64(len(buf)) > allow {
		buf = buf[:allow]
	}
	n, err := b.body.Read(buf)
	b.read += int64(n)
	if b.read > b.limit {
		b.overflowed = true
		return 0, fmt.Errorf("%w: remote file %q exceeds max read size (%d bytes)", ErrInvalidArgument, b.path, b.limit)
	}
	return n, err
}

func (b *boundedReadCloser) Close() error {
	return b.body.Close()
}

func buildFilesURL(base, remotePath, username string) string {
	q := url.Values{}
	q.Set("path", remotePath)
	if user := strings.TrimSpace(username); user != "" {
		q.Set("username", user)
	}
	return base + "/files?" + q.Encode()
}

func streamMultipartFileAsync(ctx context.Context, mw *multipart.Writer, pw *io.PipeWriter, remotePath string, content io.Reader) <-chan error {
	errCh := make(chan error, 1)
	go safego.Run("e2bclient.stream_multipart_file", func() {
		errCh <- writeMultipartFile(ctx, mw, pw, remotePath, content)
	})
	return errCh
}

func writeMultipartFile(ctx context.Context, mw *multipart.Writer, pw *io.PipeWriter, remotePath string, content io.Reader) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(err, pw.CloseWithError(err))
	}
	filename := path.Base(remotePath)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return errors.Join(err, pw.CloseWithError(err))
	}
	if _, err := io.Copy(part, content); err != nil {
		return errors.Join(err, pw.CloseWithError(err))
	}
	if err := mw.Close(); err != nil {
		return errors.Join(err, pw.CloseWithError(err))
	}
	return pw.Close()
}
