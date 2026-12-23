package runtimesnapshot

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3Config configures one S3-compatible object namespace used for both
// content-addressed blobs and SnapshotRecord catalog entries. Endpoint must be
// an absolute HTTP(S) URL; static credentials are intentionally explicit so a
// restore cannot silently depend on the host environment.
type S3Config struct {
	Endpoint        string
	Bucket          string
	Prefix          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	UsePathStyle    bool
}

type S3Store struct {
	client *s3.Client
	bucket string
	prefix string
}

// NewS3Store constructs a single S3-compatible implementation of BlobStore
// and Catalog. It does not create buckets: bucket lifecycle remains an
// administrator concern and prevents a typo from writing to a new namespace.
func NewS3Store(_ context.Context, config S3Config) (*S3Store, error) {
	endpoint := strings.TrimSpace(config.Endpoint)
	if endpoint == "" || strings.TrimSpace(config.Bucket) == "" || strings.TrimSpace(config.AccessKeyID) == "" || strings.TrimSpace(config.SecretAccessKey) == "" {
		return nil, fmt.Errorf("%w: S3 endpoint, bucket, and static credentials are required", ErrInvalid)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("%w: S3 endpoint must be an absolute HTTP(S) URL", ErrInvalid)
	}
	region := strings.TrimSpace(config.Region)
	if region == "" {
		region = "us-east-1"
	}
	awsConfig := aws.Config{
		Region:       region,
		BaseEndpoint: &endpoint,
		Credentials:  aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(config.AccessKeyID, config.SecretAccessKey, config.SessionToken)),
	}
	return &S3Store{
		client: s3.NewFromConfig(awsConfig, func(options *s3.Options) { options.UsePathStyle = config.UsePathStyle }),
		bucket: strings.TrimSpace(config.Bucket),
		prefix: strings.Trim(strings.TrimSpace(config.Prefix), "/"),
	}, nil
}

func (store *S3Store) Put(ctx context.Context, digest string, content []byte) error {
	if store == nil || store.client == nil || !validDigest(digest) || SHA256(content) != digest {
		return fmt.Errorf("%w: blob digest does not match content", ErrInvalid)
	}
	finalKey := store.blobKey(digest)
	if exists, err := store.objectExists(ctx, finalKey); err != nil {
		return err
	} else if exists {
		stored, err := store.getObject(ctx, finalKey)
		if err != nil {
			return err
		}
		if SHA256(stored) != digest || !bytes.Equal(stored, content) {
			return fmt.Errorf("%w: existing content-addressed S3 blob differs", ErrInvalid)
		}
		return nil
	}
	return store.putAtomically(ctx, finalKey, content)
}

func (store *S3Store) Get(ctx context.Context, digest string) ([]byte, error) {
	if store == nil || !validDigest(digest) {
		return nil, fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	content, err := store.getObject(ctx, store.blobKey(digest))
	if err != nil {
		return nil, err
	}
	if SHA256(content) != digest {
		return nil, fmt.Errorf("%w: stored S3 blob digest mismatch", ErrInvalid)
	}
	return content, nil
}

func (store *S3Store) Exists(ctx context.Context, digest string) (bool, error) {
	if store == nil || !validDigest(digest) {
		return false, fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	return store.objectExists(ctx, store.blobKey(digest))
}

func (store *S3Store) Delete(ctx context.Context, digest string) error {
	if store == nil || !validDigest(digest) {
		return fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	_, err := store.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(store.blobKey(digest))})
	return err
}

func (store *S3Store) catalogPut(ctx context.Context, record SnapshotRecord) error {
	if store == nil || store.client == nil || strings.TrimSpace(record.ID) == "" || strings.TrimSpace(record.Manifest.TaskID) == "" {
		return fmt.Errorf("%w: snapshot record ID and manifest task ID are required", ErrInvalid)
	}
	content, err := json.Marshal(record.Clone())
	if err != nil {
		return fmt.Errorf("encode snapshot record: %w", err)
	}
	if err := store.putAtomically(ctx, store.catalogTaskKey(record.Manifest.TaskID, record.ID), content); err != nil {
		return err
	}
	return store.putAtomically(ctx, store.catalogIndexKey(record.ID), content)
}

func (store *S3Store) catalogGet(ctx context.Context, id string) (SnapshotRecord, bool, error) {
	if store == nil || strings.TrimSpace(id) == "" {
		return SnapshotRecord{}, false, fmt.Errorf("%w: snapshot record ID is required", ErrInvalid)
	}
	content, err := store.getObject(ctx, store.catalogIndexKey(id))
	if errors.Is(err, ErrNotFound) {
		return SnapshotRecord{}, false, nil
	}
	if err != nil {
		return SnapshotRecord{}, false, err
	}
	var record SnapshotRecord
	if err := json.Unmarshal(content, &record); err != nil {
		return SnapshotRecord{}, false, fmt.Errorf("decode snapshot catalog object: %w", err)
	}
	if record.ID != id {
		return SnapshotRecord{}, false, fmt.Errorf("%w: catalog object ID mismatch", ErrInvalid)
	}
	return record.Clone(), true, nil
}

func (store *S3Store) catalogList(ctx context.Context, taskID string) ([]SnapshotRecord, error) {
	if store == nil || store.client == nil || strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("%w: task ID is required", ErrInvalid)
	}
	prefix := store.catalogTaskPrefix(taskID)
	records := make([]SnapshotRecord, 0)
	var continuation *string
	for {
		result, err := store.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(store.bucket), Prefix: aws.String(prefix), ContinuationToken: continuation})
		if err != nil {
			return nil, fmt.Errorf("list S3 snapshot catalog: %w", err)
		}
		for _, object := range result.Contents {
			if object.Key == nil {
				continue
			}
			content, err := store.getObject(ctx, *object.Key)
			if err != nil {
				return nil, fmt.Errorf("read listed S3 snapshot catalog record: %w", err)
			}
			var record SnapshotRecord
			if err := json.Unmarshal(content, &record); err != nil {
				return nil, fmt.Errorf("decode listed S3 snapshot catalog record: %w", err)
			}
			if record.Manifest.TaskID == taskID && record.Status != SnapshotSoftDeleted {
				records = append(records, record.Clone())
			}
		}
		if !aws.ToBool(result.IsTruncated) || result.NextContinuationToken == nil || *result.NextContinuationToken == "" {
			break
		}
		continuation = result.NextContinuationToken
	}
	sortSnapshotRecords(records)
	return records, nil
}

func (store *S3Store) catalogSoftDelete(ctx context.Context, id string) error {
	record, found, err := store.catalogGet(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return ErrNotFound
	}
	record.Status = SnapshotSoftDeleted
	record.UpdatedAt = time.Now().UTC()
	return store.catalogPut(ctx, record)
}

// S3Catalog exposes the Catalog facet of an S3Store. Keep this separate from
// BlobStore because Go cannot overload Put for a digest payload and a record.
type S3Catalog struct{ store *S3Store }

func (store *S3Store) Catalog() *S3Catalog { return &S3Catalog{store: store} }

func (catalog *S3Catalog) Put(ctx context.Context, record SnapshotRecord) error {
	if catalog == nil {
		return fmt.Errorf("%w: S3 catalog is required", ErrInvalid)
	}
	return catalog.store.catalogPut(ctx, record)
}

func (catalog *S3Catalog) Get(ctx context.Context, id string) (SnapshotRecord, bool, error) {
	if catalog == nil {
		return SnapshotRecord{}, false, fmt.Errorf("%w: S3 catalog is required", ErrInvalid)
	}
	return catalog.store.catalogGet(ctx, id)
}

func (catalog *S3Catalog) List(ctx context.Context, taskID string) ([]SnapshotRecord, error) {
	if catalog == nil {
		return nil, fmt.Errorf("%w: S3 catalog is required", ErrInvalid)
	}
	return catalog.store.catalogList(ctx, taskID)
}

func (catalog *S3Catalog) SoftDelete(ctx context.Context, id string) error {
	if catalog == nil {
		return fmt.Errorf("%w: S3 catalog is required", ErrInvalid)
	}
	return catalog.store.catalogSoftDelete(ctx, id)
}

func (store *S3Store) putAtomically(ctx context.Context, finalKey string, content []byte) error {
	temporaryKey, err := store.stagingKey()
	if err != nil {
		return err
	}
	if _, err := store.client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(temporaryKey), Body: bytes.NewReader(content), ContentLength: aws.Int64(int64(len(content)))}); err != nil {
		return fmt.Errorf("put S3 staging object: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = store.client.DeleteObject(cleanupCtx, &s3.DeleteObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(temporaryKey)})
	}()
	staged, err := store.getObject(ctx, temporaryKey)
	if err != nil {
		return fmt.Errorf("verify S3 staging object: %w", err)
	}
	if !bytes.Equal(staged, content) {
		return fmt.Errorf("%w: S3 staging object differs", ErrInvalid)
	}
	if _, err := store.client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(finalKey), CopySource: aws.String("/" + store.bucket + "/" + temporaryKey)}); err != nil {
		return fmt.Errorf("promote S3 staging object: %w", err)
	}
	promoted, err := store.getObject(ctx, finalKey)
	if err != nil {
		return fmt.Errorf("verify promoted S3 object: %w", err)
	}
	if !bytes.Equal(promoted, content) {
		return fmt.Errorf("%w: promoted S3 object differs", ErrInvalid)
	}
	return nil
}

func (store *S3Store) objectExists(ctx context.Context, key string) (bool, error) {
	_, err := store.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(key)})
	if isS3NotFound(err) {
		return false, nil
	}
	return err == nil, err
}

const maxSnapshotObjectBytes int64 = 64 << 20

func readLimitedObject(body io.Reader, key string, maxBytes int64) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read S3 object: %w", err)
	}
	if int64(len(content)) > maxBytes {
		return nil, fmt.Errorf("S3 object %q exceeds max size (%d bytes)", key, maxBytes)
	}
	return content, nil
}

func (store *S3Store) getObject(ctx context.Context, key string) ([]byte, error) {
	result, err := store.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(key)})
	if isS3NotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = result.Body.Close() }()
	return readLimitedObject(result.Body, key, maxSnapshotObjectBytes)
}

func (store *S3Store) blobKey(digest string) string { return store.key("blobs/sha256/" + digest) }
func (store *S3Store) catalogTaskPrefix(taskID string) string {
	return store.key("catalog/tasks/" + SHA256([]byte(taskID)) + "/")
}
func (store *S3Store) catalogTaskKey(taskID, id string) string {
	return store.catalogTaskPrefix(taskID) + SHA256([]byte(id)) + ".json"
}
func (store *S3Store) catalogIndexKey(id string) string {
	return store.key("catalog/index/" + SHA256([]byte(id)) + ".json")
}
func (store *S3Store) key(suffix string) string {
	if store.prefix == "" {
		return suffix
	}
	return store.prefix + "/" + suffix
}

func (store *S3Store) stagingKey() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate S3 staging key: %w", err)
	}
	return store.key("staging/" + fmt.Sprintf("%x", random)), nil
}

func isS3NotFound(err error) bool {
	if err == nil {
		return false
	}
	var responseErr *awshttp.ResponseError
	return errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == 404
}

var _ BlobStore = (*S3Store)(nil)
var _ Catalog = (*S3Catalog)(nil)
