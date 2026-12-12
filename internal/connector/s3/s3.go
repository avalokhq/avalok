// Package s3 is the Amazon S3 (and S3-compatible) connector: polling tail of the newest object
// under a prefix plus browse/read/search/download, built on the shared objstore engine.
//
// Required IAM permissions for the identity Avalok runs as (IRSA / EKS Pod Identity role,
// instance role or static keys):
//   - s3:ListBucket on arn:aws:s3:::BUCKET (optionally with an s3:prefix condition)
//   - s3:GetObject on arn:aws:s3:::BUCKET/PREFIX*
//   - optional s3:ListAllMyBuckets on * (lets the source picker list buckets)
//   - optional sts:AssumeRole on the role ARN when "Role to assume" is set
//   - kms:Decrypt on the key when objects use SSE-KMS
package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/objstore"
	"github.com/avalokhq/avalok/internal/model"
)

// Auth modes.
const (
	AuthDefault = "default"
	AuthStatic  = "static"
)

const defaultRegion = "us-east-1"

var noun = objstore.BucketNoun{
	Key:         "bucket",
	Label:       "Bucket",
	Placeholder: "my-app-logs",
	Help:        "Name of the S3 bucket holding the logs (just the name, not an ARN or s3:// URL).",
}

func init() {
	connector.Register(&Factory{})
}

// Factory builds S3 connectors. Clients are cached per connection.
type Factory struct {
	clients objstore.ClientCache[*clients]
}

var _ connector.Factory = (*Factory)(nil)

// clients bundles the SDK clients built from one connection.
type clients struct {
	s3       *s3.Client
	cfg      aws.Config
	region   string
	endpoint string
}

// Kind implements connector.Factory.
func (f *Factory) Kind() model.ConnectionKind { return model.ConnS3 }

func connectionFields() []connector.Field {
	return []connector.Field{
		{Key: "region", Label: "Region", Type: connector.FieldText, Placeholder: "eu-west-1",
			Help: "AWS region of your buckets, e.g. eu-west-1. Leave empty to use AWS_REGION from the Avalok pods (set automatically " +
				"by IRSA and Pod Identity), falling back to us-east-1. For S3-compatible storage use the region it expects (often us-east-1)."},
		{Key: "auth_mode", Label: "Authentication", Type: connector.FieldSelect, Required: true, Default: AuthDefault,
			Help: "How Avalok gets AWS credentials. Prefer the default chain: nothing secret is stored in Avalok.",
			Options: []connector.Option{
				{Value: AuthDefault, Label: "IAM role (recommended)",
					Help: "Uses EKS Pod Identity, IRSA (eks.amazonaws.com/role-arn on the service account), the EC2 instance role or AWS_* environment variables."},
				{Value: AuthStatic, Label: "Access keys", Help: "An IAM user's access key. Use for S3-compatible storage (MinIO, Ceph, R2) or outside AWS."},
			}},
		{Key: "access_key_id", Label: "Access key ID", Type: connector.FieldText, Required: true, Placeholder: "AKIA...",
			ShowIf: map[string][]string{"auth_mode": {AuthStatic}},
			Help:   "Access key ID of an IAM user (or the S3-compatible service) with read access to the buckets."},
		{Key: "secret_access_key", Label: "Secret access key", Type: connector.FieldPassword, Secret: true, Required: true,
			ShowIf: map[string][]string{"auth_mode": {AuthStatic}},
			Help:   "The secret that belongs to the access key ID. Stored encrypted and never shown again."},
		{Key: "session_token", Label: "Session token", Type: connector.FieldPassword, Secret: true, Advanced: true,
			ShowIf: map[string][]string{"auth_mode": {AuthStatic}},
			Help:   "Only for temporary credentials (keys starting with ASIA). They expire, so prefer a role for long-lived use."},
		{Key: "role_arn", Label: "Role to assume", Type: connector.FieldText, Placeholder: "arn:aws:iam::123456789012:role/avalok-logs-reader",
			Help: "Optional. An IAM role Avalok assumes on top of the credentials above, e.g. to read buckets in another AWS account. " +
				"Its trust policy must allow the base identity to call sts:AssumeRole."},
		{Key: "external_id", Label: "External ID", Type: connector.FieldText, Advanced: true,
			Help: "Optional. The external ID required by the assumed role's trust policy, if it has one."},
		{Key: "endpoint", Label: "Custom endpoint", Type: connector.FieldText, Placeholder: "https://minio.example.com:9000", Advanced: true,
			Help: "Only for S3-compatible storage (MinIO, Ceph, Cloudflare R2, Wasabi) or VPC interface endpoints. Leave empty for AWS S3."},
		{Key: "force_path_style", Label: "Path-style URLs", Type: connector.FieldBool, Advanced: true,
			Help: "Address buckets as https://endpoint/bucket instead of https://bucket.endpoint. Most self-hosted S3 servers (MinIO) need this."},
		{Key: "test_bucket", Label: "Test bucket", Type: connector.FieldText, Placeholder: "my-app-logs", Advanced: true,
			Help: "Optional. A bucket the connection test should try to list, to prove read access before you add sources."},
	}
}

// Schema implements connector.Factory.
func (f *Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnS3,
		DisplayName: "Amazon S3",
		Description: "Tail and browse log files in S3 buckets (ALB/CloudFront access logs, app uploads, Firehose output) " +
			"or S3-compatible storage such as MinIO. Works with EKS Pod Identity or IRSA, so no keys are needed on AWS.",
		Category: "object-storage",
		DocsPath: "/docs/sources/s3/",
		Fields:   connectionFields(),
		Sources:  []connector.SourceSchema{objstore.SourceSchema(noun, "S3")},
	}
}

var (
	roleARNRe = regexp.MustCompile(`^arn:aws[a-zA-Z-]*:iam::\d{12}:role/.+$`)
	regionRe  = regexp.MustCompile(`^[a-z0-9-]+$`)
	bucketRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]{1,61}[a-z0-9]$`)
)

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := connector.RequireFields(connectionFields(), conn.Config, conn.Secret, conn.SecretKeys); err != nil {
		return err
	}
	cfg := conn.Config
	var modeMsg, regionMsg, roleMsg, endpointMsg, bucketMsg string
	switch connector.ConfigString(cfg, "auth_mode") {
	case "", AuthDefault, AuthStatic:
	default:
		modeMsg = "unknown authentication mode"
	}
	if r := connector.ConfigString(cfg, "region"); r != "" && !regionRe.MatchString(r) {
		regionMsg = "must look like eu-west-1"
	}
	if r := connector.ConfigString(cfg, "role_arn"); r != "" && !roleARNRe.MatchString(r) {
		roleMsg = "must be an IAM role ARN like arn:aws:iam::123456789012:role/name"
	}
	if e := connector.ConfigString(cfg, "endpoint"); e != "" {
		if u, err := url.Parse(e); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			endpointMsg = "must be a URL like https://minio.example.com:9000"
		}
	}
	if b := connector.ConfigString(cfg, "test_bucket"); b != "" {
		bucketMsg = checkBucketName(b)
	}
	return connector.Invalid("auth_mode", modeMsg, "region", regionMsg, "role_arn", roleMsg, "endpoint", endpointMsg, "test_bucket", bucketMsg)
}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	return objstore.ValidateSource(src, noun, checkBucketName)
}

func checkBucketName(name string) string {
	if !bucketRe.MatchString(name) || strings.Contains(name, "..") {
		return "must be a bucket name: 3-63 lowercase letters, digits, dots and hyphens (not an ARN or s3:// URL)"
	}
	return ""
}

// newClients builds AWS config and an S3 client for conn. Nothing here calls AWS: credentials
// are resolved lazily on the first request.
func newClients(ctx context.Context, conn *model.Connection) (*clients, error) {
	cfg := conn.Config
	region := strings.TrimSpace(connector.ConfigString(cfg, "region"))
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithDefaultRegion(defaultRegion)}
	if region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	if connector.ConfigString(cfg, "auth_mode") == AuthStatic {
		opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			strings.TrimSpace(connector.ConfigString(cfg, "access_key_id")),
			strings.TrimSpace(conn.Secret["secret_access_key"]),
			strings.TrimSpace(conn.Secret["session_token"]),
		)))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("loading AWS configuration: %w", err)
	}
	if roleARN := strings.TrimSpace(connector.ConfigString(cfg, "role_arn")); roleARN != "" {
		externalID := strings.TrimSpace(connector.ConfigString(cfg, "external_id"))
		provider := stscreds.NewAssumeRoleProvider(sts.NewFromConfig(awsCfg), roleARN, func(o *stscreds.AssumeRoleOptions) {
			o.RoleSessionName = "avalok"
			if externalID != "" {
				o.ExternalID = aws.String(externalID)
			}
		})
		awsCfg.Credentials = aws.NewCredentialsCache(provider)
	}
	endpoint := strings.TrimSpace(connector.ConfigString(cfg, "endpoint"))
	pathStyle := connector.ConfigBool(cfg, "force_path_style")
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		o.UsePathStyle = pathStyle
	})
	return &clients{s3: client, cfg: awsCfg, region: awsCfg.Region, endpoint: endpoint}, nil
}

func (f *Factory) clientsFor(ctx context.Context, conn *model.Connection) (*clients, error) {
	return f.clients.Get(conn, func() (*clients, error) { return newClients(ctx, conn) })
}

// New implements connector.Factory.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, errors.New("s3: a connection and a source are required")
	}
	if err := f.ValidateSource(src.Source); err != nil {
		return nil, err
	}
	c, err := f.clientsFor(context.Background(), src.Connection)
	if err != nil {
		return nil, err
	}
	cfg := objstore.ParseSourceConfig(src.Source.Config, noun.Key)
	return objstore.New(objstore.Options{
		Store:   &store{c: c, bucket: cfg.Bucket},
		Source:  cfg,
		Display: "s3://" + cfg.Bucket + "/" + cfg.Prefix,
	}), nil
}

// Test implements connector.ConnectionTester.
func (f *Factory) Test(ctx context.Context, conn *model.Connection) []connector.TestStep {
	var steps []connector.TestStep
	c, err := newClients(ctx, conn)
	if err != nil {
		return append(steps, connector.TestStep{Name: "Loaded AWS configuration", Message: err.Error(),
			Hint: "Check the region and the AWS_* environment variables of the Avalok pods."})
	}
	static := connector.ConfigString(conn.Config, "auth_mode") == AuthStatic
	roleARN := connector.ConfigString(conn.Config, "role_arn")

	cred := connector.TestStep{Name: "Resolved credentials"}
	if c.endpoint != "" && roleARN == "" {
		// S3-compatible services usually have no STS; just make sure credentials exist.
		if creds, err := c.cfg.Credentials.Retrieve(ctx); err != nil {
			cred.Message = describe(err, "")
			cred.Hint = credentialsHint(static)
		} else {
			cred.OK = true
			cred.Message = "using access key " + maskKey(creds.AccessKeyID)
		}
	} else if id, err := sts.NewFromConfig(c.cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{}); err != nil {
		cred.Message = describe(err, "")
		cred.Hint = credentialsHint(static)
		if roleARN != "" {
			cred.Hint = "Check that the base identity may call sts:AssumeRole on " + roleARN + ", that the role's trust policy allows it " +
				"(and the external ID matches, if one is required). " + cred.Hint
		}
	} else {
		cred.OK = true
		cred.Message = "authenticated as " + aws.ToString(id.Arn)
	}
	steps = append(steps, cred)
	if !cred.OK {
		return steps
	}

	list := connector.TestStep{Name: "Listed buckets"}
	out, err := c.s3.ListBuckets(ctx, &s3.ListBucketsInput{MaxBuckets: aws.Int32(1000)})
	switch {
	case err == nil:
		list.OK = true
		list.Message = fmt.Sprintf("found %d bucket(s)", len(out.Buckets))
	case isAccessDenied(err):
		list.OK, list.Warning = true, true
		list.Message = "not allowed to list buckets"
		list.Hint = "Optional: grant s3:ListAllMyBuckets so the source picker can list buckets. Otherwise type bucket names when adding sources."
	default:
		list.Message = describe(err, "")
		list.Hint = "Check the region, the custom endpoint (if any) and network access from the Avalok pods to S3."
	}
	steps = append(steps, list)

	if bucket := connector.ConfigString(conn.Config, "test_bucket"); bucket != "" {
		step := connector.TestStep{Name: "Read bucket " + bucket}
		_, err := c.s3.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), MaxKeys: aws.Int32(1)})
		if err != nil {
			step.Message = describe(err, bucket)
			step.Hint = bucketHint(err, bucket)
		} else {
			step.OK = true
			step.Message = "listed objects in " + bucket
		}
		steps = append(steps, step)
	}
	return steps
}

func credentialsHint(static bool) string {
	if static {
		return "Check the access key ID and secret access key, and that the IAM user is active."
	}
	return "No usable AWS credentials were found. On EKS, create a Pod Identity association for the avalok service account, " +
		"or annotate it with eks.amazonaws.com/role-arn (IRSA). On EC2, attach an instance profile. Or switch to access keys."
}

func bucketHint(err error, bucket string) string {
	switch {
	case isAccessDenied(err):
		return "Grant s3:ListBucket on arn:aws:s3:::" + bucket + " and s3:GetObject on arn:aws:s3:::" + bucket +
			"/* to the identity Avalok uses. Also check the bucket policy and, for SSE-KMS, kms:Decrypt on the key."
	case errorCode(err) == "NoSuchBucket":
		return "Check the bucket name (just the name, without s3://)."
	case bucketRegion(err) != "":
		return "Set Region to " + bucketRegion(err) + ", or create a separate connection for that region."
	}
	return "Check the region, the custom endpoint (if any) and network access from the Avalok pods to S3."
}

func maskKey(k string) string {
	if len(k) <= 8 {
		return k
	}
	return k[:4] + "..." + k[len(k)-4:]
}

// Explore implements connector.Explorer.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, path string) ([]connector.ExploreItem, error) {
	c, err := f.clientsFor(ctx, conn)
	if err != nil {
		return nil, err
	}
	return objstore.Explorer{
		Noun: noun,
		Conn: conn,
		ListBuckets: func(ctx context.Context) ([]string, error) {
			var names []string
			p := s3.NewListBucketsPaginator(c.s3, &s3.ListBucketsInput{MaxBuckets: aws.Int32(1000)})
			for p.HasMorePages() && len(names) < 1000 {
				out, err := p.NextPage(ctx)
				if err != nil {
					return nil, err
				}
				for _, b := range out.Buckets {
					names = append(names, aws.ToString(b.Name))
				}
			}
			return names, nil
		},
		Open:     func(bucket string) (objstore.Store, error) { return &store{c: c, bucket: bucket}, nil },
		Describe: func(err error) string { return describe(err, "") },
	}.Explore(ctx, path)
}

// store implements objstore.Store for one bucket.
type store struct {
	c      *clients
	bucket string
}

var _ objstore.ErrorDescriber = (*store)(nil)

func (s *store) Describe(err error) string { return describe(err, s.bucket) }

func (s *store) List(ctx context.Context, prefix, cursor string, limit int) (*objstore.ListResult, error) {
	in := &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Delimiter: aws.String("/")}
	if prefix != "" {
		in.Prefix = aws.String(prefix)
	}
	if cursor != "" {
		in.ContinuationToken = aws.String(cursor)
	}
	if limit > 0 {
		in.MaxKeys = aws.Int32(int32(min(limit, 1000)))
	}
	out, err := s.c.s3.ListObjectsV2(ctx, in)
	if err != nil {
		return nil, err
	}
	res := &objstore.ListResult{}
	if aws.ToBool(out.IsTruncated) {
		res.NextCursor = aws.ToString(out.NextContinuationToken)
	}
	for _, p := range out.CommonPrefixes {
		res.Dirs = append(res.Dirs, aws.ToString(p.Prefix))
	}
	for _, o := range out.Contents {
		res.Objects = append(res.Objects, objstore.Object{
			Key: aws.ToString(o.Key), Size: aws.ToInt64(o.Size), Modified: aws.ToTime(o.LastModified), ETag: aws.ToString(o.ETag),
		})
	}
	return res, nil
}

func (s *store) Walk(ctx context.Context, prefix string, fn func(objstore.Object) error) error {
	in := &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket)}
	if prefix != "" {
		in.Prefix = aws.String(prefix)
	}
	p := s3.NewListObjectsV2Paginator(s.c.s3, in)
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range out.Contents {
			err := fn(objstore.Object{Key: aws.ToString(o.Key), Size: aws.ToInt64(o.Size), Modified: aws.ToTime(o.LastModified), ETag: aws.ToString(o.ETag)})
			if errors.Is(err, objstore.ErrStop) {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *store) Stat(ctx context.Context, key string) (*objstore.Object, error) {
	out, err := s.c.s3.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, s.notFound(err, key)
	}
	return &objstore.Object{
		Key: key, Size: aws.ToInt64(out.ContentLength), Modified: aws.ToTime(out.LastModified), ETag: aws.ToString(out.ETag),
		Gzip: strings.EqualFold(aws.ToString(out.ContentEncoding), "gzip"),
	}, nil
}

func (s *store) ReadRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	rng := fmt.Sprintf("bytes=%d-", off)
	if n > 0 {
		rng = fmt.Sprintf("bytes=%d-%d", off, off+n-1)
	}
	out, err := s.c.s3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key), Range: aws.String(rng)})
	if err != nil {
		return nil, s.notFound(err, key)
	}
	return out.Body, nil
}

func (s *store) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	out, err := s.c.s3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, 0, s.notFound(err, key)
	}
	return out.Body, aws.ToInt64(out.ContentLength), nil
}

// notFound maps missing objects to connector.ErrNotFound. A missing bucket stays an error so
// health checks report it as Down.
func (s *store) notFound(err error, key string) error {
	code := errorCode(err)
	if code == "NoSuchKey" || (code != "NoSuchBucket" && httpStatus(err) == http.StatusNotFound) {
		return fmt.Errorf("%w: %s", connector.ErrNotFound, key)
	}
	return err
}

func errorCode(err error) string {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		return ae.ErrorCode()
	}
	return ""
}

func httpStatus(err error) int {
	var re *awshttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	return 0
}

// bucketRegion returns the region S3 says a bucket lives in when a request hit the wrong one.
func bucketRegion(err error) string {
	var re *awshttp.ResponseError
	if errors.As(err, &re) && re.Response != nil && re.Response.Response != nil {
		return re.Response.Header.Get("X-Amz-Bucket-Region")
	}
	return ""
}

func isAccessDenied(err error) bool {
	switch errorCode(err) {
	case "AccessDenied", "AllAccessDisabled", "AccessDeniedException":
		return true
	}
	return httpStatus(err) == http.StatusForbidden
}

// describe turns an AWS error into one actionable sentence.
func describe(err error, bucket string) string {
	if err == nil {
		return ""
	}
	where := ""
	if bucket != "" {
		where = " on bucket " + bucket
	}
	if r := bucketRegion(err); r != "" && httpStatus(err) == http.StatusMovedPermanently {
		return fmt.Sprintf("bucket %s is in region %s: set the connection's Region to %s", bucket, r, r)
	}
	switch code := errorCode(err); code {
	case "AccessDenied", "AllAccessDisabled", "AccessDeniedException":
		if bucket != "" {
			return fmt.Sprintf("access denied%s: grant s3:ListBucket on arn:aws:s3:::%s and s3:GetObject on arn:aws:s3:::%s/*", where, bucket, bucket)
		}
		return "access denied: " + shortMessage(err)
	case "NoSuchBucket":
		return "bucket " + bucket + " does not exist"
	case "InvalidAccessKeyId":
		return "the access key ID does not exist"
	case "SignatureDoesNotMatch":
		return "the secret access key is wrong"
	case "ExpiredToken", "ExpiredTokenException", "TokenRefreshRequired":
		return "the AWS credentials have expired"
	case "PermanentRedirect", "AuthorizationHeaderMalformed", "IllegalLocationConstraintException":
		return "the bucket is in a different region than configured (" + code + "): set the connection's Region"
	case "KMS.AccessDeniedException", "KMSAccessDenied":
		return "the object is encrypted with SSE-KMS and the identity may not use the key: grant kms:Decrypt"
	case "":
	default:
		return code + ": " + shortMessage(err)
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "failed to retrieve credentials"), strings.Contains(msg, "no EC2 IMDS role found"),
		strings.Contains(msg, "get identity: get credentials"):
		return "no AWS credentials available: " + lastPart(msg)
	case strings.Contains(msg, "no such host"):
		return "cannot resolve the S3 endpoint: check the region and custom endpoint (" + lastPart(msg) + ")"
	}
	return lastPart(msg)
}

func shortMessage(err error) string {
	var ae smithy.APIError
	if errors.As(err, &ae) && ae.ErrorMessage() != "" {
		return ae.ErrorMessage()
	}
	return lastPart(err.Error())
}

// lastPart trims the SDK's "operation error S3: GetObject, https response error ..." prefix.
func lastPart(msg string) string {
	if i := strings.LastIndex(msg, ", api error "); i >= 0 {
		msg = msg[i+len(", api error "):]
	}
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return msg
}
