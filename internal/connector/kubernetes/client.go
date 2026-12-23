package kubernetes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	k8s "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/avalokhq/avalok/internal/model"
)

const (
	// callTimeout bounds non-streaming API calls.
	callTimeout = 30 * time.Second
	// aksScope is the AAD application of the AKS API server.
	aksScope = "6dae42f8-4368-4678-94ff-3960e28e3630/.default"
	// eksTokenTTL is how long a presigned EKS token is used; EKS accepts them for 15 minutes.
	eksTokenTTL = 14 * time.Minute
	// tokenRefreshMargin refreshes cached tokens this long before they expire.
	tokenRefreshMargin = 2 * time.Minute

	saDir = "/var/run/secrets/kubernetes.io/serviceaccount"
)

// clientInfo describes how a client authenticated, for connection test messages.
type clientInfo struct {
	Server   string
	Identity string // e.g. EKS caller ARN, service account name
}

// buildConfig turns connection settings into a rest.Config. For EKS without a server/CA it
// calls eks:DescribeCluster.
func buildConfig(ctx context.Context, s settings) (*rest.Config, clientInfo, error) {
	var (
		cfg  *rest.Config
		info clientInfo
		err  error
	)
	switch s.Mode {
	case ModeInCluster, "":
		cfg, err = rest.InClusterConfig()
		if err != nil {
			return nil, info, fmt.Errorf("in-cluster config: %w", err)
		}
		info.Identity = inClusterIdentity()
	case ModeKubeconfig:
		if s.Kubeconfig == "" {
			return nil, info, errors.New("no kubeconfig is set")
		}
		kc, lerr := clientcmd.Load([]byte(s.Kubeconfig))
		if lerr != nil {
			return nil, info, fmt.Errorf("parsing kubeconfig: %w", lerr)
		}
		// Checked again here: connections saved before this check existed must not run plugins.
		if err := checkKubeconfig(kc); err != nil {
			return nil, info, fmt.Errorf("kubeconfig: %w", err)
		}
		overrides := &clientcmd.ConfigOverrides{CurrentContext: s.Context}
		cfg, err = clientcmd.NewDefaultClientConfig(*kc, overrides).ClientConfig()
		if err != nil {
			return nil, info, fmt.Errorf("kubeconfig: %w", err)
		}
		cfg.ExecProvider, cfg.AuthProvider, cfg.Proxy = nil, nil, nil // belt and braces
		ctxName := s.Context
		if ctxName == "" {
			ctxName = kc.CurrentContext
		}
		if c, ok := kc.Contexts[ctxName]; ok {
			info.Identity = fmt.Sprintf("context %q, user %q", ctxName, c.AuthInfo)
		}
	case ModeEKS:
		src, ierr := newEKSAuth(ctx, s)
		if ierr != nil {
			return nil, info, ierr
		}
		server, ca := s.Server, []byte(nil)
		if s.CAData != "" {
			if ca, err = decodeCA(s.CAData); err != nil {
				return nil, info, fmt.Errorf("ca_data: %w", err)
			}
		}
		if server == "" || len(ca) == 0 {
			server, ca, err = src.describe(ctx)
			if err != nil {
				return nil, info, err
			}
		}
		cfg = &rest.Config{Host: server, TLSClientConfig: rest.TLSClientConfig{CAData: ca}}
		cfg.Wrap(bearerWrapper(src))
		info.Identity = "AWS identity for EKS cluster " + s.ClusterName
	case ModeAKS:
		src, ierr := newAKSAuth(s)
		if ierr != nil {
			return nil, info, ierr
		}
		ca, cerr := decodeCA(s.CAData)
		if cerr != nil {
			return nil, info, fmt.Errorf("ca_data: %w", cerr)
		}
		cfg = &rest.Config{Host: s.Server, TLSClientConfig: rest.TLSClientConfig{CAData: ca}}
		cfg.Wrap(bearerWrapper(src))
		info.Identity = "Azure identity"
		if s.ClientID != "" {
			info.Identity += " " + s.ClientID
		}
	default:
		return nil, info, fmt.Errorf("unknown mode %q", s.Mode)
	}
	// One clientset serves every source of the connection, so allow more than the default 5 QPS.
	cfg.QPS = 50
	cfg.Burst = 100
	cfg.UserAgent = "avalok"
	// No client-wide timeout: it would cut long-running log follows. Calls use ctx deadlines.
	cfg.Timeout = 0
	info.Server = cfg.Host
	return cfg, info, nil
}

// inClusterIdentity reads the service account name from the mounted token, best effort.
func inClusterIdentity() string {
	tok, err := os.ReadFile(saDir + "/token")
	if err != nil {
		return "pod service account"
	}
	parts := strings.Split(string(tok), ".")
	if len(parts) == 3 {
		if payload, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
			var claims struct {
				Sub string `json:"sub"`
			}
			if json.Unmarshal(payload, &claims) == nil && claims.Sub != "" {
				return claims.Sub
			}
		}
	}
	return "pod service account"
}

// tokenSource returns a bearer token for the API server.
type tokenSource interface {
	token(ctx context.Context) (string, error)
}

// bearerWrapper adds a refreshed bearer token to every request.
func bearerWrapper(src tokenSource) func(http.RoundTripper) http.RoundTripper {
	return func(next http.RoundTripper) http.RoundTripper {
		return &bearerRT{src: src, next: next}
	}
}

type bearerRT struct {
	src  tokenSource
	next http.RoundTripper
}

func (b *bearerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	tok, err := b.src.token(req.Context())
	if err != nil {
		return nil, fmt.Errorf("getting cluster token: %w", err)
	}
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	return b.next.RoundTrip(r)
}

// WrappedRoundTripper lets client-go inspect the transport chain.
func (b *bearerRT) WrappedRoundTripper() http.RoundTripper { return b.next }

// cachedToken is a token plus expiry guarded by a mutex.
type cachedToken struct {
	mu     sync.Mutex
	value  string
	expiry time.Time
}

func (c *cachedToken) get(ctx context.Context, fetch func(context.Context) (string, time.Time, error)) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.value != "" && time.Until(c.expiry) > tokenRefreshMargin {
		return c.value, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	v, exp, err := fetch(ctx)
	if err != nil {
		return "", err
	}
	c.value, c.expiry = v, exp
	return v, nil
}

// eksAuth produces aws-iam-authenticator style tokens: a presigned STS GetCallerIdentity URL
// bound to the cluster name through the x-k8s-aws-id header.
type eksAuth struct {
	cluster string
	aws     aws.Config
	presign *sts.PresignClient
	cache   cachedToken
}

func newEKSAuth(ctx context.Context, s settings) (*eksAuth, error) {
	if s.ClusterName == "" || s.Region == "" {
		return nil, errors.New("EKS needs a cluster name and region")
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(s.Region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS credentials: %w", err)
	}
	if s.RoleARN != "" {
		cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), s.RoleARN,
			func(o *stscreds.AssumeRoleOptions) { o.RoleSessionName = "avalok" }))
	}
	return &eksAuth{cluster: s.ClusterName, aws: cfg, presign: sts.NewPresignClient(sts.NewFromConfig(cfg))}, nil
}

func (e *eksAuth) token(ctx context.Context) (string, error) {
	return e.cache.get(ctx, func(ctx context.Context) (string, time.Time, error) {
		req, err := e.presign.PresignGetCallerIdentity(ctx, &sts.GetCallerIdentityInput{}, func(o *sts.PresignOptions) {
			o.ClientOptions = append(o.ClientOptions, func(so *sts.Options) {
				so.APIOptions = append(so.APIOptions,
					smithyhttp.AddHeaderValue("x-k8s-aws-id", e.cluster),
					smithyhttp.AddHeaderValue("X-Amz-Expires", "60"))
			})
		})
		if err != nil {
			return "", time.Time{}, fmt.Errorf("presigning sts:GetCallerIdentity: %w", err)
		}
		return "k8s-aws-v1." + base64.RawURLEncoding.EncodeToString([]byte(req.URL)), time.Now().Add(eksTokenTTL), nil
	})
}

// callerARN returns the AWS identity in use.
func (e *eksAuth) callerARN(ctx context.Context) (string, error) {
	out, err := sts.NewFromConfig(e.aws).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.Arn), nil
}

// describe looks up the cluster endpoint and CA.
func (e *eksAuth) describe(ctx context.Context) (string, []byte, error) {
	out, err := eks.NewFromConfig(e.aws).DescribeCluster(ctx, &eks.DescribeClusterInput{Name: aws.String(e.cluster)})
	if err != nil {
		return "", nil, fmt.Errorf("eks:DescribeCluster %s: %w", e.cluster, err)
	}
	if out.Cluster == nil || out.Cluster.Endpoint == nil || out.Cluster.CertificateAuthority == nil {
		return "", nil, fmt.Errorf("eks:DescribeCluster %s returned no endpoint (is the cluster active?)", e.cluster)
	}
	ca, err := decodeCA(aws.ToString(out.Cluster.CertificateAuthority.Data))
	if err != nil {
		return "", nil, fmt.Errorf("cluster CA: %w", err)
	}
	return aws.ToString(out.Cluster.Endpoint), ca, nil
}

// aksAuth gets AAD tokens for the AKS API server.
type aksAuth struct {
	cred  azcore.TokenCredential
	cache cachedToken
}

func newAKSAuth(s settings) (*aksAuth, error) {
	if s.ClientID == "" {
		cred, err := azidentity.NewDefaultAzureCredential(nil)
		if err != nil {
			return nil, fmt.Errorf("azure credentials: %w", err)
		}
		return &aksAuth{cred: cred}, nil
	}
	// A specific identity: workload identity when the pod is federated, else managed identity.
	var chain []azcore.TokenCredential
	if wi, err := azidentity.NewWorkloadIdentityCredential(&azidentity.WorkloadIdentityCredentialOptions{ClientID: s.ClientID}); err == nil {
		chain = append(chain, wi)
	}
	mi, err := azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{ID: azidentity.ClientID(s.ClientID)})
	if err == nil {
		chain = append(chain, mi)
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("azure credentials for client %s: %w", s.ClientID, err)
	}
	cred, err := azidentity.NewChainedTokenCredential(chain, nil)
	if err != nil {
		return nil, fmt.Errorf("azure credentials: %w", err)
	}
	return &aksAuth{cred: cred}, nil
}

func (a *aksAuth) token(ctx context.Context) (string, error) {
	return a.cache.get(ctx, func(ctx context.Context) (string, time.Time, error) {
		tok, err := a.cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{aksScope}})
		if err != nil {
			return "", time.Time{}, err
		}
		return tok.Token, tok.ExpiresOn, nil
	})
}

// ---- process-wide cluster cache ----

// clusterLinger keeps an unreferenced cluster around briefly so that tails restarted by the hub
// and periodic discovery reuse the clientset and informers instead of re-listing.
const clusterLinger = 2 * time.Minute

var registry = struct {
	sync.Mutex
	m map[string]*cluster
}{m: map[string]*cluster{}}

// cluster is the shared state for one connection version: one clientset, one pod informer per
// namespace in use, and a cap on concurrent log streams.
type cluster struct {
	key      string
	conn     model.Connection
	settings settings
	label    string
	slots    chan struct{}

	refs  int // guarded by registry
	timer *time.Timer

	mu        sync.Mutex
	cs        k8s.Interface
	info      clientInfo
	informers map[string]*nsInformer
	closed    bool
}

func cacheKey(conn *model.Connection) string {
	return fmt.Sprintf("%s@%d", conn.ID, conn.UpdatedAt.UnixNano())
}

// acquire returns the shared cluster for conn, creating it when needed. Pair with release.
func acquire(conn *model.Connection) *cluster {
	key := cacheKey(conn)
	registry.Lock()
	defer registry.Unlock()
	c := registry.m[key]
	if c == nil {
		s := parseSettings(conn)
		cp := *conn
		c = &cluster{
			key:       key,
			conn:      cp,
			settings:  s,
			label:     s.clusterLabel(conn),
			slots:     make(chan struct{}, s.MaxStreams),
			informers: map[string]*nsInformer{},
		}
		registry.m[key] = c
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.refs++
	return c
}

// release drops a reference; the cluster shuts down after clusterLinger without references.
func release(c *cluster) {
	registry.Lock()
	defer registry.Unlock()
	c.refs--
	if c.refs > 0 {
		return
	}
	c.timer = time.AfterFunc(clusterLinger, func() {
		registry.Lock()
		if c.refs > 0 || registry.m[c.key] != c {
			registry.Unlock()
			return
		}
		delete(registry.m, c.key)
		registry.Unlock()
		c.shutdown()
	})
}

func (c *cluster) shutdown() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for ns, inf := range c.informers {
		inf.stop()
		delete(c.informers, ns)
	}
	c.cs = nil
}

// client returns the shared clientset, building it on first use. Failures are not cached.
func (c *cluster) client(ctx context.Context) (k8s.Interface, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("connection closed")
	}
	if c.cs != nil {
		return c.cs, nil
	}
	cfg, info, err := buildConfig(ctx, c.settings)
	if err != nil {
		return nil, err
	}
	cs, err := k8s.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("creating client: %w", err)
	}
	c.cs, c.info = cs, info
	return cs, nil
}

// withCluster runs fn with a shared client for a saved connection, or a throwaway client for
// an unsaved one (no ID).
func withCluster(ctx context.Context, conn *model.Connection, fn func(cs k8s.Interface, c *cluster) error) error {
	if conn.ID == "" {
		s := parseSettings(conn)
		cfg, _, err := buildConfig(ctx, s)
		if err != nil {
			return err
		}
		cs, err := k8s.NewForConfig(cfg)
		if err != nil {
			return err
		}
		return fn(cs, &cluster{conn: *conn, settings: s, label: s.clusterLabel(conn)})
	}
	c := acquire(conn)
	defer release(c)
	cs, err := c.client(ctx)
	if err != nil {
		return err
	}
	return fn(cs, c)
}
