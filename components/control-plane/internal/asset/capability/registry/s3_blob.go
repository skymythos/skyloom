package capabilityregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type S3BlobConfig struct {
	Endpoint, AccessKey, SecretKey, Bucket, Prefix, Region string
	Secure                                                 bool
}

type S3BlobStore struct {
	client         *minio.Client
	bucket, prefix string
}

func NewS3BlobStore(ctx context.Context, config S3BlobConfig) (*S3BlobStore, error) {
	if strings.TrimSpace(config.Endpoint) == "" || config.AccessKey == "" || config.SecretKey == "" || config.Bucket == "" {
		return nil, ErrInvalid
	}
	client, err := minio.New(config.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(config.AccessKey, config.SecretKey, ""), Secure: config.Secure, Region: config.Region})
	if err != nil {
		return nil, err
	}
	exists, err := client.BucketExists(ctx, config.Bucket)
	if err != nil {
		return nil, fmt.Errorf("inspect capability bucket: %w", err)
	}
	if !exists {
		if err := client.MakeBucket(ctx, config.Bucket, minio.MakeBucketOptions{Region: config.Region}); err != nil {
			return nil, fmt.Errorf("create capability bucket: %w", err)
		}
	}
	return &S3BlobStore{client: client, bucket: config.Bucket, prefix: strings.Trim(strings.TrimSpace(config.Prefix), "/")}, nil
}

func (store *S3BlobStore) key(digest string) string {
	if store.prefix == "" {
		return "sha256/" + digest
	}
	return store.prefix + "/sha256/" + digest
}

func (store *S3BlobStore) Put(ctx context.Context, source io.Reader, maxBytes int64) (Blob, error) {
	if store == nil || source == nil || maxBytes <= 0 {
		return Blob{}, ErrInvalid
	}
	content, err := io.ReadAll(io.LimitReader(source, maxBytes+1))
	if err != nil {
		return Blob{}, err
	}
	if int64(len(content)) > maxBytes {
		return Blob{}, ErrBlobTooLarge
	}
	digest := sha256.Sum256(content)
	blob := Blob{SHA256: hex.EncodeToString(digest[:]), Size: int64(len(content))}
	key := store.key(blob.SHA256)
	if info, statErr := store.client.StatObject(ctx, store.bucket, key, minio.StatObjectOptions{}); statErr == nil {
		if info.Size != blob.Size {
			return Blob{}, errors.New("content-addressed S3 object size conflict")
		}
		return blob, nil
	}
	_, err = store.client.PutObject(ctx, store.bucket, key, bytes.NewReader(content), blob.Size, minio.PutObjectOptions{ContentType: "application/zip", UserMetadata: map[string]string{"sha256": blob.SHA256}})
	if err != nil {
		return Blob{}, fmt.Errorf("put capability object: %w", err)
	}
	return blob, nil
}

func (store *S3BlobStore) Open(ctx context.Context, digest string) (io.ReadCloser, Blob, error) {
	if store == nil || len(digest) != 64 || !isHex(digest) {
		return nil, Blob{}, ErrBlobNotFound
	}
	key := store.key(digest)
	info, err := store.client.StatObject(ctx, store.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return nil, Blob{}, ErrBlobNotFound
	}
	object, err := store.client.GetObject(ctx, store.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, Blob{}, err
	}
	return object, Blob{SHA256: digest, Size: info.Size}, nil
}

var _ BlobStore = (*S3BlobStore)(nil)
