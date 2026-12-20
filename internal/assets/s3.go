package assets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithy "github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// S3Config configures an S3-compatible asset backend. Credentials never live
// here; they come from MOBIKI_S3_* environment variables or the standard AWS
// credential chain (shared config, IAM role, etc.).
type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	Prefix    string
	PathStyle bool
}

// S3Backend stores asset objects in an S3-compatible bucket (AWS S3, Cloudflare
// R2, Backblaze B2, Garage, or another S3-compatible service). Construction does
// not perform network I/O; connectivity is only checked on the first asset
// operation.
type S3Backend struct {
	client *s3.Client
	bucket string
	prefix string
}

// NewS3Backend builds a lazy S3 backend. It validates the basic configuration
// and prepares the AWS SDK v2 client; no bucket request is made at startup.
func NewS3Backend(ctx context.Context, cfg S3Config) (*S3Backend, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.Bucket = strings.TrimSpace(cfg.Bucket)
	cfg.Region = strings.TrimSpace(cfg.Region)
	cfg.Prefix = strings.TrimSpace(cfg.Prefix)
	if cfg.Bucket == "" {
		return nil, errors.New("assets: s3 bucket is required")
	}
	if strings.ContainsAny(cfg.Bucket, "/\\ \t\r\n") {
		return nil, errors.New("assets: invalid s3 bucket name")
	}
	if cfg.Region == "" {
		return nil, errors.New("assets: s3 region is required")
	}
	if cfg.Prefix != "" {
		if !strings.HasSuffix(cfg.Prefix, "/") {
			cfg.Prefix += "/"
		}
	}

	accessKey := strings.TrimSpace(os.Getenv("MOBIKI_S3_ACCESS_KEY_ID"))
	secretKey := strings.TrimSpace(os.Getenv("MOBIKI_S3_SECRET_ACCESS_KEY"))
	sessionToken := strings.TrimSpace(os.Getenv("MOBIKI_S3_SESSION_TOKEN"))
	if accessKey != "" || secretKey != "" {
		if accessKey == "" || secretKey == "" {
			return nil, errors.New("assets: MOBIKI_S3_ACCESS_KEY_ID and MOBIKI_S3_SECRET_ACCESS_KEY must be set together")
		}
	}

	opts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(cfg.Region),
		// Bound backend requests so an unresponsive or misconfigured endpoint
		// cannot pin server or worker goroutines indefinitely.
		awsconfig.WithHTTPClient(&http.Client{Timeout: 2 * time.Minute}),
	}
	if accessKey != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(accessKey, secretKey, sessionToken),
		))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("%w: load AWS config: %s", ErrBackend, redactS3Secrets(err.Error()))
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.UsePathStyle = cfg.PathStyle
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		// Keep checksums optional for broad S3-compatible interoperability.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	return &S3Backend{client: client, bucket: cfg.Bucket, prefix: cfg.Prefix}, nil
}

// Name implements Backend.
func (b *S3Backend) Name() string { return "s3" }

// ObjectKey returns the deterministic object key for a validated kind, asset ID
// and leaf name. Original upload filenames never appear in keys.
func (b *S3Backend) ObjectKey(kind, assetID, leaf string) (string, error) {
	if !isAssetKind(kind) {
		return "", fmt.Errorf("%w: invalid kind", ErrInvalidID)
	}
	if err := validateAssetID(assetID); err != nil {
		return "", err
	}
	switch leaf {
	case "content", "asset.json":
	default:
		return "", fmt.Errorf("%w: invalid object leaf", ErrInvalidID)
	}
	return b.prefix + kind + "/" + assetID + "/" + leaf, nil
}

func (b *S3Backend) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if r == nil {
		return errors.New("assets: nil S3 reader")
	}
	if size < 0 {
		return errors.New("assets: invalid S3 object size")
	}
	input := &s3.PutObjectInput{
		Bucket:        aws.String(b.bucket),
		Key:           aws.String(key),
		Body:          r,
		ContentLength: aws.Int64(size),
	}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}
	if _, err := b.client.PutObject(ctx, input); err != nil {
		return s3OpError("put", err)
	}
	return nil
}

func (b *S3Backend) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	out, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, s3OpError("get", err)
	}
	if out.Body == nil {
		return nil, fmt.Errorf("%w: s3 get returned empty body", ErrBackend)
	}
	return out.Body, nil
}

func (b *S3Backend) Stat(ctx context.Context, key string) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	out, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return 0, s3OpError("head", err)
	}
	if out.ContentLength == nil {
		return 0, nil
	}
	return *out.ContentLength, nil
}

func (b *S3Backend) Delete(ctx context.Context, key string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	}); err != nil {
		if IsNotFound(err) {
			return nil
		}
		return s3OpError("delete", err)
	}
	return nil
}

func s3OpError(op string, err error) error {
	if err == nil {
		return nil
	}
	var apiErr smithy.APIError
	var respErr *smithyhttp.ResponseError
	status := 0
	if errors.As(err, &respErr) {
		status = respErr.HTTPStatusCode()
	}
	code := ""
	if errors.As(err, &apiErr) {
		code = apiErr.ErrorCode()
	}
	if code == "NoSuchBucket" {
		return fmt.Errorf("%w: s3 %s failed: %s", ErrBackend, op, redactS3Secrets(err.Error()))
	}
	if status == 404 || code == "NoSuchKey" || code == "NotFound" {
		return fmt.Errorf("%w: s3 %s: %s", errBackendNotFound, op, redactS3Secrets(err.Error()))
	}
	return fmt.Errorf("%w: s3 %s failed: %s", ErrBackend, op, redactS3Secrets(err.Error()))
}

// redactS3Secrets removes credential values from backend error text. SDK
// errors normally do not include them, but this keeps logs and job errors safe
// even if an endpoint or transport echoes request details.
func redactS3Secrets(msg string) string {
	names := []string{
		"MOBIKI_S3_ACCESS_KEY_ID", "MOBIKI_S3_SECRET_ACCESS_KEY", "MOBIKI_S3_SESSION_TOKEN",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	}
	var pairs []string
	for _, name := range names {
		val := strings.TrimSpace(os.Getenv(name))
		if len(val) >= 4 {
			pairs = append(pairs, val, "[redacted]")
		}
	}
	if len(pairs) == 0 {
		return msg
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}
