// Package requirementsnapshot supplies the narrow S3-compatible immutable
// object primitive shared by the Control Plane writer and Runner reader.
package requirementsnapshot

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3Config contains process-local static credentials. It is deliberately not
// serializable into an execution manifest; a task-scoped credential lease is
// a future replacement, not an implied property of this adapter.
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

func NewS3Store(config S3Config) (*S3Store, error) {
	endpoint := strings.TrimSpace(config.Endpoint)
	if endpoint == "" || strings.TrimSpace(config.Bucket) == "" || strings.TrimSpace(config.AccessKeyID) == "" || strings.TrimSpace(config.SecretAccessKey) == "" {
		return nil, errors.New("S3 endpoint, bucket, and static credentials are required")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("S3 endpoint must be an absolute HTTP(S) URL")
	}
	region := strings.TrimSpace(config.Region)
	if region == "" {
		region = "us-east-1"
	}
	awsConfig := aws.Config{Region: region, BaseEndpoint: &endpoint, Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(config.AccessKeyID, config.SecretAccessKey, config.SessionToken))}
	return &S3Store{client: s3.NewFromConfig(awsConfig, func(options *s3.Options) { options.UsePathStyle = config.UsePathStyle }), bucket: strings.TrimSpace(config.Bucket), prefix: strings.Trim(strings.TrimSpace(config.Prefix), "/")}, nil
}

// PutImmutable stores content at a caller-selected immutable key. Repeated
// writes are accepted only when the existing bytes are identical.
func (store *S3Store) PutImmutable(ctx context.Context, key string, content []byte) error {
	if store == nil || store.client == nil || !validKey(key) {
		return errors.New("invalid S3 immutable object")
	}
	key = store.key(key)
	if exists, err := store.exists(ctx, key); err != nil {
		return err
	} else if exists {
		stored, err := store.get(ctx, key, int64(len(content)))
		if err != nil {
			return err
		}
		if !bytes.Equal(stored, content) {
			return errors.New("existing immutable S3 object differs")
		}
		return nil
	}
	return store.putAtomically(ctx, key, content)
}

// Get returns a bounded object. maxBytes is mandatory to make an untrusted
// object store unable to force an unbounded in-memory read.
func (store *S3Store) Get(ctx context.Context, key string, maxBytes int64) ([]byte, error) {
	if store == nil || store.client == nil || !validKey(key) || maxBytes <= 0 {
		return nil, errors.New("invalid S3 immutable object read")
	}
	return store.get(ctx, store.key(key), maxBytes)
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
		_, _ = store.client.DeleteObject(context.WithoutCancel(ctx), &s3.DeleteObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(temporaryKey)})
	}()
	staged, err := store.get(ctx, temporaryKey, int64(len(content)))
	if err != nil {
		return fmt.Errorf("verify S3 staging object: %w", err)
	}
	if !bytes.Equal(staged, content) {
		return errors.New("S3 staging object differs")
	}
	if _, err := store.client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(finalKey), CopySource: aws.String("/" + store.bucket + "/" + temporaryKey)}); err != nil {
		return fmt.Errorf("promote S3 object: %w", err)
	}
	promoted, err := store.get(ctx, finalKey, int64(len(content)))
	if err != nil {
		return fmt.Errorf("verify promoted S3 object: %w", err)
	}
	if !bytes.Equal(promoted, content) {
		return errors.New("promoted S3 object differs")
	}
	return nil
}

func (store *S3Store) exists(ctx context.Context, key string) (bool, error) {
	_, err := store.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(key)})
	if isNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

func (store *S3Store) get(ctx context.Context, key string, maxBytes int64) ([]byte, error) {
	result, err := store.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(store.bucket), Key: aws.String(key)})
	if isNotFound(err) {
		return nil, errors.New("S3 immutable object not found")
	}
	if err != nil {
		return nil, err
	}
	defer result.Body.Close()
	content, err := io.ReadAll(io.LimitReader(result.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read S3 object: %w", err)
	}
	if int64(len(content)) > maxBytes {
		return nil, errors.New("S3 immutable object exceeds limit")
	}
	return content, nil
}

func (store *S3Store) key(value string) string {
	if store.prefix == "" {
		return value
	}
	return store.prefix + "/" + value
}

func (store *S3Store) stagingKey() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return store.key("staging/" + fmt.Sprintf("%x", random)), nil
}

func validKey(value string) bool {
	return value != "" && !strings.HasPrefix(value, "/") && path.Clean(value) == value && value != "."
}

func isNotFound(err error) bool {
	var responseErr *awshttp.ResponseError
	return errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == 404
}
