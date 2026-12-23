package requirementsnapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// PutFile 把本地文件流式上传到 key，返回内容的 sha256（十六进制）和字节数。
// 文件不会整体读入内存。先算哈希，再回到开头上传，以便 SDK 对 http 端点签名。
func (store *S3Store) PutFile(ctx context.Context, key, path, mediaType string) (string, int64, error) {
	if store == nil || store.client == nil || !validKey(key) {
		return "", 0, errors.New("invalid S3 file upload")
	}
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, fmt.Errorf("hash upload file: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}
	input := &s3.PutObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(store.key(key)), Body: file, ContentLength: aws.Int64(size)}
	if mediaType != "" {
		input.ContentType = aws.String(mediaType)
	}
	if _, err := store.client.PutObject(ctx, input); err != nil {
		return "", 0, fmt.Errorf("put S3 file: %w", err)
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

// GetFile 把对象流式下载到 dest。对象超过 maxBytes 时报错，并且不留下 dest。
func (store *S3Store) GetFile(ctx context.Context, key, dest string, maxBytes int64) error {
	if store == nil || store.client == nil || !validKey(key) || maxBytes <= 0 || dest == "" {
		return errors.New("invalid S3 file download")
	}
	result, err := store.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(store.key(key))})
	if isNotFound(err) {
		return errors.New("S3 object not found")
	}
	if err != nil {
		return err
	}
	defer func() { _ = result.Body.Close() }()
	return writeLimited(dest, result.Body, maxBytes)
}

func writeLimited(dest string, body io.Reader, maxBytes int64) (err error) {
	temporary, err := os.CreateTemp(filepath.Dir(dest), ".download-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(temporary.Name())
		}
	}()
	written, err := io.Copy(temporary, io.LimitReader(body, maxBytes+1))
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("download S3 object: %w", err)
	}
	if written > maxBytes {
		return errors.New("S3 object exceeds limit")
	}
	return os.Rename(temporary.Name(), dest)
}

// PresignGet 返回带 ttl 有效期的预签名 GET 地址。
func (store *S3Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if store == nil || store.client == nil || !validKey(key) || ttl <= 0 {
		return "", errors.New("invalid S3 presign request")
	}
	request, err := s3.NewPresignClient(store.client).PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(store.key(key))}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("presign S3 object: %w", err)
	}
	return request.URL, nil
}
