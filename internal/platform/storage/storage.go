// Package storage is the client for DigitalOcean Spaces, an S3-compatible
// object store (ADR-0008). It issues presigned PUT/GET URLs so the Go
// backend never proxies file bytes itself: the client uploads/downloads
// directly against Spaces using a URL this package signs.
package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// presignTTL is how long an upload or download URL stays valid. No ADR
// sets this; 15 minutes is a reasonable default for a client that's
// expected to use the URL right away.
const presignTTL = 15 * time.Minute

type Client struct {
	presign *s3.PresignClient
	bucket  string
}

// New builds a Client against a region's Spaces endpoint
// (https://<region>.digitaloceanspaces.com). Spaces is accessed with a
// static access key/secret pair (SPACES_KEY/SPACES_SECRET), not an IAM
// role or the AWS credential chain — DigitalOcean has neither — so the
// credentials are passed in directly instead of using the SDK's default
// credential discovery.
func New(key, secret, bucket, region string) *Client {
	cfg := aws.Config{
		Region:      region,
		Credentials: credentials.NewStaticCredentialsProvider(key, secret, ""),
	}
	endpoint := fmt.Sprintf("https://%s.digitaloceanspaces.com", region)

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
	})

	return &Client{presign: s3.NewPresignClient(client), bucket: bucket}
}

// PresignUpload returns a URL the client PUTs the file's bytes to
// directly, with the given Content-Type, valid for presignTTL.
func (c *Client) PresignUpload(ctx context.Context, key, contentType string) (string, error) {
	req, err := c.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(presignTTL))
	if err != nil {
		return "", fmt.Errorf("presigning upload: %w", err)
	}
	return req.URL, nil
}

// PresignDownload returns a URL the client GETs the file's bytes from
// directly, valid for presignTTL.
func (c *Client) PresignDownload(ctx context.Context, key string) (string, error) {
	req, err := c.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(presignTTL))
	if err != nil {
		return "", fmt.Errorf("presigning download: %w", err)
	}
	return req.URL, nil
}
