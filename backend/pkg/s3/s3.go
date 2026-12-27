package s3

import (
	"bytes"
	"cmp"
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
)

type (
	Configuration struct {
		ID              string
		Name            string
		Endpoint        string
		Bucket          string
		Region          string
		AccessKeyID     string
		SecretAccessKey string
		Prefix          string
		UseSSL          bool
		ForcePathStyle  bool
	}

	gcsHttpSigner struct {
		wrapped awss3.HTTPSignerV4
	}
)

const (
	RepositoryReasonMissingBucket     = "missing_bucket"
	RepositoryReasonMissingRepository = "missing_repository"
	connectionTestPayload             = "arcane-s3-connection-test"
	reachableTimeout                  = 30 * time.Second
)

func (c Configuration) Normalized() Configuration {
	return Configuration{
		ID:              strings.TrimSpace(c.ID),
		Name:            strings.TrimSpace(c.Name),
		Endpoint:        strings.TrimSpace(c.Endpoint),
		Bucket:          strings.TrimSpace(c.Bucket),
		Region:          strings.TrimSpace(c.Region),
		AccessKeyID:     strings.TrimSpace(c.AccessKeyID),
		SecretAccessKey: strings.TrimSpace(c.SecretAccessKey),
		Prefix:          strings.Trim(strings.TrimSpace(c.Prefix), "/"),
		UseSSL:          c.UseSSL,
		ForcePathStyle:  c.ForcePathStyle,
	}
}

func ValidateEndpoint(endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil
	}
	candidate := endpoint
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return fmt.Errorf("invalid S3 endpoint: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("invalid S3 endpoint: only http and https are supported")
	}
	if parsed.Host == "" {
		return errors.New("invalid S3 endpoint: host is required")
	}
	if parsed.User != nil {
		return errors.New("invalid S3 endpoint: credentials in the URL are not allowed")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || parsed.RawFragment != "" {
		return errors.New("invalid S3 endpoint: query strings and fragments are not allowed")
	}
	return nil
}

func (c Configuration) Validate(requireSecret bool) error {
	c = c.Normalized()
	if c.Name == "" {
		return errors.New("name is required")
	}
	if c.Bucket == "" {
		return errors.New("bucket is required")
	}
	if c.Endpoint == "" && c.Region == "" {
		return errors.New("region is required for AWS S3")
	}
	if err := ValidateEndpoint(c.Endpoint); err != nil {
		return err
	}
	if c.AccessKeyID == "" {
		return errors.New("access key ID is required")
	}
	if requireSecret && c.SecretAccessKey == "" {
		return errors.New("secret access key is required")
	}
	return nil
}

func ConnectionFieldsEqual(a, b Configuration) bool {
	a, b = a.Normalized(), b.Normalized()
	return a.Endpoint == b.Endpoint &&
		a.Bucket == b.Bucket &&
		a.Region == b.Region &&
		a.AccessKeyID == b.AccessKeyID &&
		a.UseSSL == b.UseSSL &&
		a.ForcePathStyle == b.ForcePathStyle
}

func (c Configuration) EndpointURL() string {
	endpoint := strings.TrimSpace(c.Endpoint)
	if endpoint == "" {
		return ""
	}
	if rawScheme, rest, hasScheme := strings.Cut(endpoint, "://"); hasScheme &&
		(strings.EqualFold(rawScheme, "http") || strings.EqualFold(rawScheme, "https")) {
		endpoint = rest
	}
	scheme := kit.Ternary(c.UseSSL, "https://", "http://")
	return scheme + strings.TrimRight(endpoint, "/")
}

func (c Configuration) RusticEnvironment(rootParts ...string) []string {
	c = c.Normalized()
	repositoryParts := append([]string{"/", c.Prefix}, rootParts...)
	region := cmp.Or(c.Region, "us-east-1")
	environment := []string{
		"RUSTIC_REPOSITORY=opendal:s3",
		"RUSTIC_REPO_OPT_BUCKET=" + c.Bucket,
		"RUSTIC_REPO_OPT_ROOT=" + path.Join(repositoryParts...),
		"AWS_ACCESS_KEY_ID=" + c.AccessKeyID,
		"AWS_SECRET_ACCESS_KEY=" + c.SecretAccessKey,
		"AWS_EC2_METADATA_DISABLED=true",
		// Object Lock requires a checksum; Content-MD5 also works on stores without flexible checksums.
		"OPENDAL_CHECKSUM_ALGORITHM=md5",
		"RUSTIC_REPO_OPT_HTTP_CONNECT_TIMEOUT=10s",
	}
	if endpoint := c.EndpointURL(); endpoint != "" {
		environment = append(environment, "RUSTIC_REPO_OPT_ENDPOINT="+endpoint)
	}
	environment = append(
		environment,
		"RUSTIC_REPO_OPT_REGION="+region,
		"AWS_REGION="+region,
	)
	if !c.ForcePathStyle {
		// Rustic maps RUSTIC_REPO_OPT_* to kebab-case, whereas OpenDAL requires snake_case keys via OPENDAL_*.
		environment = append(environment, "OPENDAL_ENABLE_VIRTUAL_HOST_STYLE=true")
	}
	return environment
}

func TestConnection(ctx context.Context, configuration Configuration) (err error) {
	configuration = configuration.Normalized()
	if validateErr := configuration.Validate(true); validateErr != nil {
		return validateErr
	}
	client, err := newClient(ctx, configuration)
	if err != nil {
		return fmt.Errorf("failed to upload S3 connection test object: %w", err)
	}
	payload := []byte(connectionTestPayload)
	remoteKey := path.Join(configuration.Prefix, ".arcane-connection-test-"+uuid.New().String())
	if putObjectErr := putObject(ctx, client, configuration.Bucket, remoteKey, payload); putObjectErr != nil {
		return fmt.Errorf("failed to upload S3 connection test object: %w", putObjectErr)
	}

	deleted := false
	defer func() {
		if deleted {
			return
		}
		if cleanupErr := deleteObject(context.WithoutCancel(ctx), client, configuration.Bucket, remoteKey); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("failed to clean up S3 connection test object: %w", cleanupErr))
		}
	}()

	downloaded, err := getObject(ctx, client, configuration.Bucket, remoteKey)
	if err != nil {
		return fmt.Errorf("failed to download S3 connection test object: %w", err)
	}
	if !bytes.Equal(downloaded, payload) {
		return errors.New("S3 connection test object contents did not match")
	}
	if deleteObjectErr := deleteObject(ctx, client, configuration.Bucket, remoteKey); deleteObjectErr != nil {
		return fmt.Errorf("failed to delete S3 connection test object: %w", deleteObjectErr)
	}
	deleted = true
	return nil
}

func CheckReachable(ctx context.Context, configuration Configuration) error {
	configuration = configuration.Normalized()
	client, err := newClient(ctx, configuration)
	if err != nil {
		return fmt.Errorf("failed to configure S3 destination %s: %w", configuration.Name, err)
	}
	checkCtx, cancel := context.WithTimeout(ctx, reachableTimeout)
	defer cancel()
	err = checkBackupObject(checkCtx, client, configuration.Bucket, path.Join(configuration.Prefix, "config"))
	sendErr, unanswered := errors.AsType[*url.Error](err)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case checkCtx.Err() != nil:
		return common.Classify(common.ErrTimeout, fmt.Errorf("S3 destination %s did not answer within %s", configuration.Name, reachableTimeout))
	case unanswered:
		return common.NewAPIError(
			fmt.Sprintf("S3 destination %s cannot be reached: %s", configuration.Name, sendErr.Err), common.APIErrorCodeInternalServerError, http.StatusBadGateway,
		)
	}
	return nil
}

func CheckRepository(ctx context.Context, configuration Configuration, root, snapshotID string) (types.BackupRepositoryObservation, error) {
	configuration = configuration.Normalized()
	if err := configuration.Validate(true); err != nil {
		return types.BackupRepositoryObservation{}, err
	}
	client, err := newClient(ctx, configuration)
	if err != nil {
		return types.BackupRepositoryObservation{}, fmt.Errorf("failed to configure S3 repository check: %w", err)
	}
	configKey := path.Join(configuration.Prefix, root, "config")
	if checkBackupObjectErr := checkBackupObject(ctx, client, configuration.Bucket, configKey); checkBackupObjectErr != nil {
		if isMissingResource(checkBackupObjectErr, "NoSuchBucket") {
			return types.BackupRepositoryObservation{Reason: RepositoryReasonMissingBucket}, nil
		}
		if isMissingResource(checkBackupObjectErr, "NoSuchKey") {
			return types.BackupRepositoryObservation{Reason: RepositoryReasonMissingRepository}, nil
		}
		return types.BackupRepositoryObservation{}, checkBackupObjectErr
	}
	if snapshotID == "" {
		return types.BackupRepositoryObservation{Available: true}, nil
	}
	snapshotKey := path.Join(configuration.Prefix, root, "snapshots", snapshotID)
	if checkBackupObjectErr2 := checkBackupObject(ctx, client, configuration.Bucket, snapshotKey); checkBackupObjectErr2 != nil {
		if isMissingResource(checkBackupObjectErr2, "NoSuchKey") {
			return types.BackupRepositoryObservation{Available: true}, nil
		}
		if isMissingResource(checkBackupObjectErr2, "NoSuchBucket") {
			return types.BackupRepositoryObservation{Reason: RepositoryReasonMissingBucket}, nil
		}
		return types.BackupRepositoryObservation{}, checkBackupObjectErr2
	}
	return types.BackupRepositoryObservation{Available: true, SnapshotAvailable: true}, nil
}

// A one-byte GET preserves the named S3 errors that generic HEAD responses omit.
func checkBackupObject(ctx context.Context, client *awss3.Client, bucket, key string) error {
	object, err := client.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Range: aws.String("bytes=0-0")})
	if err != nil {
		return err
	}
	return object.Body.Close()
}

func ListRepositoryRoots(ctx context.Context, configuration Configuration, root string) ([]string, error) {
	configuration = configuration.Normalized()
	if err := configuration.Validate(true); err != nil {
		return nil, err
	}
	client, err := newClient(ctx, configuration)
	if err != nil {
		return nil, fmt.Errorf("failed to configure S3 repository listing: %w", err)
	}
	prefix := path.Join(configuration.Prefix, strings.Trim(root, "/")) + "/"
	var roots []string
	paginator := awss3.NewListObjectsV2Paginator(client, &awss3.ListObjectsV2Input{
		Bucket:    aws.String(configuration.Bucket),
		Prefix:    aws.String(prefix),
		Delimiter: aws.String("/"),
	})
	for paginator.HasMorePages() {
		page, nextPageErr := paginator.NextPage(ctx)
		if nextPageErr != nil {
			return nil, fmt.Errorf("failed to list S3 repository roots: %w", nextPageErr)
		}
		for _, commonPrefix := range page.CommonPrefixes {
			if name := strings.Trim(strings.TrimPrefix(kit.FromPtr(commonPrefix.Prefix), prefix), "/"); name != "" {
				roots = append(roots, name)
			}
		}
	}
	return roots, nil
}

func isMissingResource(err error, codes ...string) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return slices.Contains(codes, apiErr.ErrorCode())
}

func (s *gcsHttpSigner) SignHTTP(ctx context.Context, creds aws.Credentials, req *http.Request, payloadHash, service, region string, signingTime time.Time, optFns ...func(*v4.SignerOptions)) error {
	req.Header.Del("Accept-Encoding")
	return s.wrapped.SignHTTP(ctx, creds, req, payloadHash, service, region, signingTime, optFns...)
}

func newClient(ctx context.Context, configuration Configuration) (*awss3.Client, error) {
	awsConfiguration, err := awsconfig.LoadDefaultConfig(
		ctx,
		awsconfig.WithRegion(cmp.Or(configuration.Region, "us-east-1")),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(configuration.AccessKeyID, configuration.SecretAccessKey, "")),
	)
	if err != nil {
		return nil, err
	}
	endpoint := configuration.EndpointURL()
	return awss3.NewFromConfig(awsConfiguration, func(options *awss3.Options) {
		options.UsePathStyle = configuration.ForcePathStyle
		// S3-compatible stores such as GCS reject the SDK's default flexible checksums.
		options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		if endpoint != "" {
			options.BaseEndpoint = aws.String(endpoint)
		}
		if endpoint == "https://storage.googleapis.com" {
			options.HTTPSignerV4 = &gcsHttpSigner{wrapped: options.HTTPSignerV4}
		}
	}), nil
}

func putObject(ctx context.Context, client *awss3.Client, bucket, key string, payload []byte) error {
	checksum := md5.Sum(payload)
	_, err := client.PutObject(ctx, &awss3.PutObjectInput{
		ContentMD5:    aws.String(base64.StdEncoding.EncodeToString(checksum[:])),
		Bucket:        aws.String(bucket),
		Key:           aws.String(key),
		Body:          bytes.NewReader(payload),
		ContentLength: new(int64(len(payload))),
		ContentType:   aws.String("application/gzip"),
	})
	return err
}

func getObject(ctx context.Context, client *awss3.Client, bucket, key string) ([]byte, error) {
	output, err := client.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return nil, err
	}
	payload, readErr := io.ReadAll(output.Body)
	closeErr := output.Body.Close()
	if readErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return payload, nil
}

func deleteObject(ctx context.Context, client *awss3.Client, bucket, key string) error {
	_, err := client.DeleteObject(ctx, &awss3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	return err
}
