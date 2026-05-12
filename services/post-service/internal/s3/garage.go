package s3

import (
	"context"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
)

// MediaStore is the interface for object storage operations.
type MediaStore interface {
	// Upload stores body at key in the configured bucket.
	// Returns the public URL of the stored object.
	Upload(ctx context.Context, key string, body io.Reader, contentType string, contentLength int64) (string, error)
	// Ping does a HeadBucket to verify connectivity at startup.
	Ping(ctx context.Context) error
}

// garageStore wraps an aws-sdk-go-v2 S3 client pointed at Garage.
type garageStore struct {
	client   *awss3.Client
	bucket   string
	endpoint string
}

// New creates a MediaStore connected to Garage S3.
// Uses BaseEndpoint (the non-deprecated replacement for EndpointResolverWithOptions).
func New(ctx context.Context, endpoint, accessKey, secretKey, region, bucket string) (MediaStore, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		),
	)
	if err != nil {
		return nil, err
	}

	client := awss3.NewFromConfig(cfg, func(o *awss3.Options) {
		// BaseEndpoint is the current (non-deprecated) way to set a custom endpoint.
		o.BaseEndpoint = aws.String(endpoint)
		// Garage requires path-style addressing: http://host/bucket/key
		// Virtual-hosted-style (http://bucket.host/key) is NOT supported.
		o.UsePathStyle = true
	})

	return &garageStore{client: client, bucket: bucket, endpoint: endpoint}, nil
}

// Upload sends the body stream directly to Garage.
// ContentLength must be known in advance (use r.ContentLength from HTTP request).
func (g *garageStore) Upload(ctx context.Context, key string, body io.Reader, contentType string, contentLength int64) (string, error) {
	_, err := g.client.PutObject(ctx, &awss3.PutObjectInput{
		Bucket:        aws.String(g.bucket),
		Key:           aws.String(key),
		Body:          body,
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(contentLength),
	})
	if err != nil {
		return "", err
	}
	// Return the canonical path-style URL for the uploaded object.
	return fmt.Sprintf("%s/%s/%s", g.endpoint, g.bucket, key), nil
}

// Ping verifies Garage connectivity by performing a HeadBucket.
func (g *garageStore) Ping(ctx context.Context) error {
	_, err := g.client.HeadBucket(ctx, &awss3.HeadBucketInput{
		Bucket: aws.String(g.bucket),
	})
	return err
}
