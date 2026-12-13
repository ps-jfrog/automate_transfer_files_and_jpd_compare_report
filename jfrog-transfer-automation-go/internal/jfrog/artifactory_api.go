package jfrog

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/logx"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/util"
)

// HTTPStatusError is returned for any non-2xx Artifactory response (the
// equivalent of requests.exceptions.HTTPError).
type HTTPStatusError struct {
	StatusCode int
	URL        string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP %d for url: %s", e.StatusCode, e.URL)
}

// ArtifactoryClient talks to the Artifactory REST API with a Bearer token.
type ArtifactoryClient struct {
	baseURL     string
	token       string
	verifySSL   bool
	timeout     time.Duration
	storageWait int
	httpClient  *http.Client
}

// NewArtifactoryClient builds a client. timeoutSeconds <= 0 means no timeout.
func NewArtifactoryClient(baseURL, accessToken string, verifySSL bool, timeoutSeconds, storageCalculationWaitSeconds int) *ArtifactoryClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	tlsCfg := &tls.Config{}
	if !verifySSL {
		tlsCfg.InsecureSkipVerify = true
	} else if pool := extraRootCAs(); pool != nil {
		tlsCfg.RootCAs = pool
	}
	tr.TLSClientConfig = tlsCfg
	timeout := time.Duration(timeoutSeconds) * time.Second
	if timeoutSeconds < 0 {
		timeout = 0
	}
	// The timeout bounds connecting and waiting for the response headers, not the
	// whole body transfer, so a large storageinfo payload can stream slowly.
	if timeout > 0 {
		tr.DialContext = (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext
		tr.TLSHandshakeTimeout = timeout
		tr.ResponseHeaderTimeout = timeout
	}
	return &ArtifactoryClient{
		baseURL:     baseURL,
		token:       accessToken,
		verifySSL:   verifySSL,
		timeout:     timeout,
		storageWait: storageCalculationWaitSeconds,
		httpClient:  &http.Client{Transport: tr},
	}
}

// extraRootCAs appends the bundle named by REQUESTS_CA_BUNDLE / SSL_CERT_FILE
// (common CA-bundle environment variables) to the system pool. Unreadable or
// unparsable bundles are ignored.
func extraRootCAs() *x509.CertPool {
	for _, name := range []string{"REQUESTS_CA_BUNDLE", "SSL_CERT_FILE"} {
		path := os.Getenv(name)
		if path == "" {
			continue
		}
		pem, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if pool.AppendCertsFromPEM(pem) {
			return pool
		}
	}
	return nil
}

// apiURL builds the URL for an endpoint whether baseURL is the platform URL
// or already ends in /artifactory.
func (c *ArtifactoryClient) apiURL(endpoint string) string {
	base := strings.TrimRight(c.baseURL, "/")
	if strings.HasSuffix(base, "/artifactory") {
		return base + "/" + endpoint
	}
	return base + "/artifactory/" + endpoint
}

func (c *ArtifactoryClient) request(method, endpoint, context string) ([]byte, error) {
	url := c.apiURL(endpoint)
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		label := context
		if label == "" {
			label = endpoint
		}
		if resp.StatusCode == http.StatusUnauthorized {
			logx.Errorf("%s failed: 401 Unauthorized for %s. "+
				"The access token may lack admin permissions or has expired. %s",
				label, url, util.HintScenarioB)
		} else {
			logx.Errorf("%s failed: HTTP %d for %s. %s", label, resp.StatusCode, url, util.HintScenarioB)
		}
		return nil, &HTTPStatusError{StatusCode: resp.StatusCode, URL: url}
	}
	return body, nil
}

func decodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// CalculateStorage triggers storage calculation and then sleeps a fixed time
// (waitSeconds, or the instance default when it is 0).
func (c *ArtifactoryClient) CalculateStorage(waitSeconds int) error {
	body, err := c.request(http.MethodPost, "api/storageinfo/calculate", "Storage calculation")
	if err != nil {
		return err
	}
	var data map[string]any
	if err := decodeJSON(body, &data); err != nil {
		return fmt.Errorf("invalid JSON in storage calculation response: %w", err)
	}
	info := any("N/A")
	if v, ok := data["info"]; ok {
		info = v
	}
	logx.Infof("Storage calculation scheduled: %v", info)
	if waitSeconds == 0 {
		waitSeconds = c.storageWait
	}
	if waitSeconds > 0 {
		logx.Infof("Waiting %d seconds for storage calculation to complete...", waitSeconds)
		time.Sleep(time.Duration(waitSeconds) * time.Second)
		logx.Infof("Storage calculation wait completed")
	}
	return nil
}

// GetStorageInfoRaw returns the undecoded storageinfo body (key order intact).
func (c *ArtifactoryClient) GetStorageInfoRaw() ([]byte, error) {
	return c.request(http.MethodGet, "api/storageinfo", "Storage info retrieval")
}

// GetStorageInfo returns the decoded storageinfo document. Numbers are
// json.Number so large byte counts survive.
func (c *ArtifactoryClient) GetStorageInfo() (map[string]any, error) {
	body, err := c.GetStorageInfoRaw()
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := decodeJSON(body, &out); err != nil {
		return nil, fmt.Errorf("invalid JSON in storage info response: %w", err)
	}
	return out, nil
}

// GetRepositories returns the union of repositories of the given types,
// de-duplicated by "key" with first-seen order preserved. Entries without a
// key are dropped.
func (c *ArtifactoryClient) GetRepositories(repoTypes []string) ([]map[string]any, error) {
	all := []map[string]any{}
	seen := map[string]bool{}
	for _, rt := range repoTypes {
		body, err := c.request(http.MethodGet, "api/repositories?type="+rt,
			fmt.Sprintf("Repository listing (type=%s)", rt))
		if err != nil {
			return nil, err
		}
		var repos []map[string]any
		if err := decodeJSON(body, &repos); err != nil {
			return nil, fmt.Errorf("invalid JSON in repository listing (type=%s): %w", rt, err)
		}
		for _, r := range repos {
			key, _ := r["key"].(string)
			if key != "" && !seen[key] {
				seen[key] = true
				all = append(all, r)
			}
		}
	}
	return all, nil
}
