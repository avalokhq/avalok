package agent

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cloud metadata probes use 500ms timeouts per request so non-cloud hosts start instantly, and
// never go through a proxy (link-local metadata endpoints are only reachable directly).
const (
	metaTimeout = 500 * time.Millisecond
	metaIP      = "169.254.169.254"
	maxTags     = 50
)

var metaClient = &http.Client{
	Transport: &http.Transport{
		Proxy:       nil,
		DialContext: (&net.Dialer{Timeout: metaTimeout}).DialContext,
	},
}

// CollectFacts returns host facts plus cloud metadata when available.
func CollectFacts(ctx context.Context, cfg *Config) map[string]string {
	facts := map[string]string{
		"os":   runtime.GOOS,
		"arch": runtime.GOARCH,
		"cpus": strconv.Itoa(runtime.NumCPU()),
	}
	if cfg.ClusterMode() {
		if ns := PodNamespace(); ns != "" {
			facts["namespace"] = ns
		}
	}
	if !flagBool(cfg.CloudFacts, true) {
		return facts
	}
	tags := flagBool(cfg.CloudTags, true)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		got []map[string]string
	)
	for _, probe := range []func(context.Context, bool) map[string]string{awsFacts, azureFacts, gcpFacts} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if f := probe(ctx, tags); len(f) > 0 {
				mu.Lock()
				got = append(got, f)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(got) > 0 {
		for k, v := range got[0] {
			facts[k] = v
		}
	}
	return facts
}

// metaGet performs one metadata request with the short timeout.
func metaGet(ctx context.Context, method, url string, hdr map[string]string) (*http.Response, []byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, metaTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, nil, false
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := metaClient.Do(req)
	if err != nil {
		return nil, nil, false
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, nil, false
	}
	return resp, b, true
}

// awsFacts uses IMDSv2: a session token, the identity document and (when instance metadata
// tags are enabled on the instance) the tags.
func awsFacts(ctx context.Context, tags bool) map[string]string {
	base := "http://" + metaIP
	_, tok, ok := metaGet(ctx, http.MethodPut, base+"/latest/api/token", map[string]string{"X-aws-ec2-metadata-token-ttl-seconds": "300"})
	if !ok || len(tok) == 0 {
		return nil
	}
	h := map[string]string{"X-aws-ec2-metadata-token": string(tok)}
	_, doc, ok := metaGet(ctx, http.MethodGet, base+"/latest/dynamic/instance-identity/document", h)
	if !ok {
		return nil
	}
	var id struct {
		AccountID        string `json:"accountId"`
		Region           string `json:"region"`
		AvailabilityZone string `json:"availabilityZone"`
		InstanceID       string `json:"instanceId"`
		InstanceType     string `json:"instanceType"`
		ImageID          string `json:"imageId"`
	}
	if json.Unmarshal(doc, &id) != nil || id.InstanceID == "" {
		return nil
	}
	f := map[string]string{
		"cloud":         "aws",
		"account":       id.AccountID,
		"region":        id.Region,
		"zone":          id.AvailabilityZone,
		"instance_id":   id.InstanceID,
		"instance_type": id.InstanceType,
		"image_id":      id.ImageID,
	}
	if tags {
		if _, keys, ok := metaGet(ctx, http.MethodGet, base+"/latest/meta-data/tags/instance", h); ok {
			n := 0
			for _, k := range strings.Split(strings.TrimSpace(string(keys)), "\n") {
				k = strings.TrimSpace(k)
				if k == "" || n >= maxTags {
					continue
				}
				if _, v, ok := metaGet(ctx, http.MethodGet, base+"/latest/meta-data/tags/instance/"+k, h); ok {
					f["tag:"+k] = string(v)
					n++
				}
			}
		}
	}
	return dropEmpty(f)
}

func azureFacts(ctx context.Context, tags bool) map[string]string {
	_, b, ok := metaGet(ctx, http.MethodGet, "http://"+metaIP+"/metadata/instance?api-version=2021-02-01", map[string]string{"Metadata": "true"})
	if !ok {
		return nil
	}
	var doc struct {
		Compute struct {
			SubscriptionID    string `json:"subscriptionId"`
			ResourceGroupName string `json:"resourceGroupName"`
			VMID              string `json:"vmId"`
			Name              string `json:"name"`
			Location          string `json:"location"`
			Zone              string `json:"zone"`
			VMSize            string `json:"vmSize"`
			TagsList          []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"tagsList"`
		} `json:"compute"`
	}
	if json.Unmarshal(b, &doc) != nil || doc.Compute.VMID == "" {
		return nil
	}
	c := doc.Compute
	f := map[string]string{
		"cloud":          "azure",
		"subscription":   c.SubscriptionID,
		"resource_group": c.ResourceGroupName,
		"instance_id":    c.VMID,
		"instance_name":  c.Name,
		"region":         c.Location,
		"zone":           c.Zone,
		"instance_type":  c.VMSize,
	}
	if tags {
		for i, t := range c.TagsList {
			if i >= maxTags {
				break
			}
			f["tag:"+t.Name] = t.Value
		}
	}
	return dropEmpty(f)
}

// gcpFacts queries the metadata server by IP (no DNS lookup of metadata.google.internal)
// and checks the Metadata-Flavor response header.
func gcpFacts(ctx context.Context, _ bool) map[string]string {
	h := map[string]string{"Metadata-Flavor": "Google"}
	resp, b, ok := metaGet(ctx, http.MethodGet, "http://"+metaIP+"/computeMetadata/v1/instance/?recursive=true", h)
	if !ok || resp.Header.Get("Metadata-Flavor") != "Google" {
		return nil
	}
	var doc struct {
		ID          json.Number `json:"id"`
		Name        string      `json:"name"`
		Zone        string      `json:"zone"`        // projects/<num>/zones/<zone>
		MachineType string      `json:"machineType"` // projects/<num>/machineTypes/<type>
	}
	if json.Unmarshal(b, &doc) != nil || doc.ID == "" {
		return nil
	}
	zone := last(doc.Zone)
	region := zone
	if i := strings.LastIndexByte(zone, '-'); i > 0 {
		region = zone[:i]
	}
	f := map[string]string{
		"cloud":         "gcp",
		"instance_id":   doc.ID.String(),
		"instance_name": doc.Name,
		"zone":          zone,
		"region":        region,
		"instance_type": last(doc.MachineType),
	}
	if _, p, ok := metaGet(ctx, http.MethodGet, "http://"+metaIP+"/computeMetadata/v1/project/project-id", h); ok {
		f["project"] = string(p)
		f["account"] = string(p)
	}
	return dropEmpty(f)
}

func last(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func dropEmpty(m map[string]string) map[string]string {
	for k, v := range m {
		if v == "" {
			delete(m, k)
		}
	}
	return m
}
