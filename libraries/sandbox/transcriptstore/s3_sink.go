package transcriptstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3Config configures the S3-backed BlobSink for zstd transcript segments and presigned artifact URLs.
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

// S3BlobSink implements BlobSink over S3-compatible object storage.
type S3BlobSink struct {
	client    *s3.Client
	presigner *s3.PresignClient
	bucket    string
	prefix    string
}

// NewS3BlobSink validates cfg and returns an S3BlobSink ready for segment reads/writes and presigning.
func NewS3BlobSink(cfg S3Config) (*S3BlobSink, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" || strings.TrimSpace(cfg.Bucket) == "" || strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return nil, fmt.Errorf("%w: S3 endpoint, bucket, and credentials are required", ErrInvalidArgument)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: S3 endpoint must be an HTTP(S) URL", ErrInvalidArgument)
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	awsCfg := aws.Config{
		Region:       region,
		BaseEndpoint: &endpoint,
		Credentials: aws.NewCredentialsCache(
			credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, cfg.SessionToken),
		),
	}
	client := s3.NewFromConfig(awsCfg, func(opts *s3.Options) {
		opts.UsePathStyle = cfg.UsePathStyle
	})
	return &S3BlobSink{
		client:    client,
		presigner: s3.NewPresignClient(client),
		bucket:    strings.TrimSpace(cfg.Bucket),
		prefix:    strings.Trim(strings.TrimSpace(cfg.Prefix), "/"),
	}, nil
}

// PutSegment uploads a finalized zstd segment object with application/zstd content type.
func (s *S3BlobSink) PutSegment(ctx context.Context, objectKey string, body []byte) error {
	fullKey, err := s.fullKey(objectKey)
	if err != nil {
		return err
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(fullKey),
		Body:          bytes.NewReader(body),
		ContentLength: aws.Int64(int64(len(body))),
		ContentType:   aws.String("application/zstd"),
	})
	return err
}

// GetSegment opens a streaming reader to the stored zstd segment object.
func (s *S3BlobSink) GetSegment(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	fullKey, err := s.fullKey(objectKey)
	if err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(fullKey),
	})
	if err != nil {
		var respErr *awshttp.ResponseError
		if errors.As(err, &respErr) && respErr.HTTPStatusCode() == 404 {
			return nil, fmt.Errorf("%w: %s", ErrObjectNotFound, objectKey)
		}
		return nil, err
	}
	return out.Body, nil
}

// HeadObject checks whether objectKey exists in S3 and returns its ContentLength.
func (s *S3BlobSink) HeadObject(ctx context.Context, objectKey string) (int64, bool, error) {
	fullKey, err := s.fullKey(objectKey)
	if err != nil {
		return 0, false, err
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(fullKey),
	})
	if err != nil {
		var respErr *awshttp.ResponseError
		if errors.As(err, &respErr) && respErr.HTTPStatusCode() == 404 {
			return 0, false, nil
		}
		return 0, false, err
	}
	return aws.ToInt64(out.ContentLength), true, nil
}

// PresignArtifactPut issues a single-key, bounded-duration PUT URL so sandboxes can bypass
// control-plane workers when uploading large build outputs or recordings (>16 MiB).
func (s *S3BlobSink) PresignArtifactPut(ctx context.Context, objectKey string, contentLength int64, ttl time.Duration) (string, error) {
	fullKey, err := s.fullKey(objectKey)
	if err != nil {
		return "", err
	}
	if ttl <= 0 || contentLength < 0 {
		return "", fmt.Errorf("%w: positive ttl and non-negative contentLength required", ErrInvalidArgument)
	}
	input := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(fullKey),
	}
	if contentLength > 0 {
		input.ContentLength = aws.Int64(contentLength)
	}
	signed, err := s.presigner.PresignPutObject(ctx, input, func(opts *s3.PresignOptions) {
		opts.Expires = ttl
	})
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

const managedTranscriptLifecycleRuleID = "fusion-managed-transcripts-expiration"

// EnsureLifecycleRule installs or updates a bucket expiration rule for transcripts under s.prefix,
// preserving unrelated lifecycle rules already configured on a shared bucket.
func (s *S3BlobSink) EnsureLifecycleRule(ctx context.Context, retentionDays int) error {
	if retentionDays <= 0 {
		return nil
	}
	existingRules, err := s.readExistingLifecycleRules(ctx)
	if err != nil {
		return err
	}
	prefix := s.lifecycleFilterPrefix()
	days := clampRetentionDays(retentionDays)
	if hasMatchingTranscriptLifecycleRule(existingRules, prefix, days) {
		return nil
	}
	merged := mergeTranscriptLifecycleRule(existingRules, prefix, days)
	_, err = s.client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
		Bucket: aws.String(s.bucket),
		LifecycleConfiguration: &s3types.BucketLifecycleConfiguration{
			Rules: merged,
		},
	})
	return err
}

func hasMatchingTranscriptLifecycleRule(existing []s3types.LifecycleRule, prefix string, retentionDays int32) bool {
	for _, r := range existing {
		if aws.ToString(r.ID) != managedTranscriptLifecycleRuleID {
			continue
		}
		return r.Status == s3types.ExpirationStatusEnabled &&
			r.Filter != nil && aws.ToString(r.Filter.Prefix) == prefix &&
			r.Expiration != nil && aws.ToInt32(r.Expiration.Days) == retentionDays
	}
	return false
}

func clampRetentionDays(days int) int32 {
	const maxRetentionDays = 36500
	if days <= 0 {
		return 0
	}
	if days > maxRetentionDays || days > math.MaxInt32 {
		return maxRetentionDays
	}
	return int32(days)
}

func (s *S3BlobSink) lifecycleFilterPrefix() string {
	prefix := strings.Trim(s.prefix, "/")
	if prefix != "" {
		return prefix + "/"
	}
	return ""
}

func (s *S3BlobSink) readExistingLifecycleRules(ctx context.Context) ([]s3types.LifecycleRule, error) {
	out, err := s.client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{
		Bucket: aws.String(s.bucket),
	})
	if err == nil {
		return out.Rules, nil
	}
	if isNoSuchLifecycleError(err) {
		return nil, nil
	}
	return nil, err
}

func isNoSuchLifecycleError(err error) bool {
	var respErr *awshttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == httpStatusNotFound {
		return true
	}
	var coded interface{ ErrorCode() string }
	return errors.As(err, &coded) && coded.ErrorCode() == "NoSuchLifecycleConfiguration"
}

const httpStatusNotFound = 404

func mergeTranscriptLifecycleRule(existing []s3types.LifecycleRule, prefix string, retentionDays int32) []s3types.LifecycleRule {
	merged := make([]s3types.LifecycleRule, 0, len(existing)+1)
	for _, r := range existing {
		if aws.ToString(r.ID) != managedTranscriptLifecycleRuleID {
			merged = append(merged, r)
		}
	}
	return append(merged, s3types.LifecycleRule{
		ID:         aws.String(managedTranscriptLifecycleRuleID),
		Status:     s3types.ExpirationStatusEnabled,
		Filter:     &s3types.LifecycleRuleFilter{Prefix: aws.String(prefix)},
		Expiration: &s3types.LifecycleExpiration{Days: aws.Int32(retentionDays)},
	})
}

func (s *S3BlobSink) fullKey(raw string) (string, error) {
	trimmed := strings.TrimLeft(strings.TrimSpace(raw), "/")
	if trimmed == "" || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("%w: invalid object key %q", ErrInvalidArgument, raw)
	}
	if s.prefix == "" {
		return path.Clean(trimmed), nil
	}
	return path.Clean(s.prefix + "/" + trimmed), nil
}
