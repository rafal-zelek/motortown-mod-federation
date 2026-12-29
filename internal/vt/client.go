// Package vt performs optional independent VirusTotal verification and explicit creator uploads.
package vt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type State string

const (
	NoCredential State = "no_credential"
	Unavailable  State = "unavailable"
	Absent       State = "absent"
	Clean        State = "clean"
	Findings     State = "findings"
)

type VTReport struct {
	State           State  `json:"state"`
	ArtifactSHA256  string `json:"artifactSha256"`
	ReportID        string `json:"reportId"`
	ReportTimestamp string `json:"reportTimestamp"`
	// Engines counts the engines that gave a verdict. Reports recorded by an
	// older mtmod leave it out.
	Engines  int                `json:"engines,omitempty"`
	Findings []security.Finding `json:"findings"`
}
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
	// PollInterval is the pause of WaitAnalysis. Zero means 30 seconds, which
	// stays within the free API quota.
	PollInterval time.Duration
}

func (c Client) client() *http.Client {
	client := &http.Client{Timeout: 5 * time.Minute}
	if c.HTTPClient != nil {
		copy := *c.HTTPClient
		client = &copy
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}
func (c Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return "https://www.virustotal.com"
}
func (c Client) request(ctx context.Context, method, path string, body io.Reader, key credentials.Secret) (*http.Request, error) {
	base, err := url.Parse(c.base())
	if err != nil || base.User != nil || base.RawQuery != "" || base.Fragment != "" || base.Path != "" {
		return nil, fmt.Errorf("invalid VT API base URL")
	}
	ip := net.ParseIP(base.Hostname())
	local := strings.EqualFold(base.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
	if !(base.Scheme == "https" && base.Host == "www.virustotal.com") && !(c.BaseURL != "" && local && (base.Scheme == "http" || base.Scheme == "https")) {
		return nil, fmt.Errorf("untrusted VT API base URL")
	}
	r, e := http.NewRequestWithContext(ctx, method, c.base()+path, body)
	if e == nil {
		r.Header.Set("x-apikey", string(key))
		r.Header.Set("Accept", "application/json")
	}
	return r, e
}
func GetFile(ctx context.Context, sha string, key credentials.Secret) (VTReport, error) {
	return (Client{}).GetFile(ctx, sha, key)
}
func (c Client) GetFile(ctx context.Context, sha string, key credentials.Secret) (VTReport, error) {
	out := VTReport{State: Unavailable, ArtifactSHA256: sha}
	if !security.ValidSHA256(sha) {
		return out, fmt.Errorf("invalid SHA-256")
	}
	if len(key) == 0 {
		out.State = NoCredential
		return out, nil
	}
	req, e := c.request(ctx, "GET", "/api/v3/files/"+sha, nil, key)
	if e != nil {
		return out, fmt.Errorf("VT request construction failed")
	}
	resp, e := c.client().Do(req)
	if e != nil {
		return out, fmt.Errorf("VT request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		out.State = Absent
		return out, nil
	}
	if resp.StatusCode != 200 {
		return out, fmt.Errorf("VT HTTP status %d", resp.StatusCode)
	}
	return ParseReport(resp.Body, sha)
}

// ParseReport validates a public VT file response without making any network request.
func ParseReport(reader io.Reader, sha string) (VTReport, error) {
	out := VTReport{State: Unavailable, ArtifactSHA256: sha}
	var wire struct {
		Data struct {
			ID         string `json:"id"`
			Attributes struct {
				SHA256  string         `json:"sha256"`
				Date    int64          `json:"last_analysis_date"`
				Stats   map[string]int `json:"last_analysis_stats"`
				Results map[string]struct {
					Category string `json:"category"`
					Engine   string `json:"engine_name"`
					Version  string `json:"engine_version"`
					Result   string `json:"result"`
				} `json:"last_analysis_results"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if e := json.NewDecoder(io.LimitReader(reader, 8<<20)).Decode(&wire); e != nil {
		return out, fmt.Errorf("invalid VT response")
	}
	if sha == "" {
		sha = wire.Data.ID
		out.ArtifactSHA256 = sha
	}
	if !security.ValidSHA256(sha) || wire.Data.ID != sha || wire.Data.Attributes.SHA256 != sha {
		return out, fmt.Errorf("VT response artifact identity mismatch")
	}
	if wire.Data.Attributes.Date <= 0 || len(wire.Data.Attributes.Results) == 0 || len(wire.Data.Attributes.Stats) == 0 {
		return out, fmt.Errorf("VT report unavailable")
	}
	counts := map[string]int{}
	substantive := 0
	for id, r := range wire.Data.Attributes.Results {
		if id == "" || r.Engine == "" {
			return out, fmt.Errorf("invalid VT detector identity")
		}
		switch r.Category {
		case "harmless", "undetected", "malicious", "suspicious":
			substantive++
		case "timeout", "confirmed-timeout", "failure", "type-unsupported":
		default:
			return out, fmt.Errorf("unknown VT detector category")
		}
		if (r.Category == "malicious" || r.Category == "suspicious") && r.Result == "" {
			return out, fmt.Errorf("missing VT detector result")
		}
		counts[r.Category]++
	}
	for category, count := range wire.Data.Attributes.Stats {
		if count < 0 || counts[category] != count {
			return out, fmt.Errorf("inconsistent VT analysis statistics")
		}
		delete(counts, category)
	}
	if len(counts) > 0 || substantive == 0 {
		return out, fmt.Errorf("VT report inconclusive")
	}
	out.ReportID = wire.Data.ID
	out.ReportTimestamp = time.Unix(wire.Data.Attributes.Date, 0).UTC().Format(time.RFC3339)
	out.State = Clean
	out.Engines = substantive
	for id, r := range wire.Data.Attributes.Results {
		if r.Category != "malicious" && r.Category != "suspicious" {
			continue
		}
		out.Findings = append(out.Findings, security.Finding{Provider: "virustotal", ArtifactSHA256: sha, DetectorID: id, Category: r.Category, Engine: r.Engine, EngineVersion: r.Version, Result: r.Result, ReportID: out.ReportID, ReportTimestamp: out.ReportTimestamp})
	}
	sortFindings(out.Findings)
	if len(out.Findings) > 0 {
		out.State = Findings
	}
	return out, nil
}

type UploadResult struct {
	AnalysisID     string `json:"analysisId"`
	ArtifactSHA256 string `json:"artifactSha256"`
}

func (c Client) Upload(ctx context.Context, path string, key credentials.Secret) (UploadResult, error) {
	var out UploadResult
	if len(key) == 0 {
		return out, fmt.Errorf("VT credential required")
	}
	f, e := os.Open(path)
	if e != nil {
		return out, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return out, e
	}
	if st.Size() > 650<<20 {
		return out, fmt.Errorf("VT upload exceeds 650 MiB")
	}
	if _, e = c.request(ctx, "POST", "/api/v3/files", nil, key); e != nil {
		return out, e
	}
	target := c.base() + "/api/v3/files"
	if st.Size() > 32<<20 {
		target, e = c.uploadURL(ctx, key)
		if e != nil {
			return out, e
		}
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return out, e
	}
	out.ArtifactSHA256 = hex.EncodeToString(h.Sum(nil))
	if _, e = f.Seek(0, 0); e != nil {
		return out, e
	}
	var header bytes.Buffer
	w := multipart.NewWriter(&header)
	if _, e = w.CreateFormFile("file", filepath.Base(path)); e != nil {
		return out, e
	}
	prefix := append([]byte(nil), header.Bytes()...)
	header.Reset()
	if e = w.Close(); e != nil {
		return out, e
	}
	suffix := append([]byte(nil), header.Bytes()...)
	body := io.MultiReader(bytes.NewReader(prefix), f, bytes.NewReader(suffix))
	req, e := http.NewRequestWithContext(ctx, "POST", target, body)
	if e != nil {
		return out, fmt.Errorf("VT upload request failed")
	}
	req.Header.Set("x-apikey", string(key))
	req.Header.Set("Accept", "application/json")
	req.ContentLength = int64(len(prefix)) + st.Size() + int64(len(suffix))
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, e := c.client().Do(req)
	if e != nil {
		return out, fmt.Errorf("VT upload failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return out, fmt.Errorf("VT upload HTTP status %d", resp.StatusCode)
	}
	var wire struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&wire) != nil || wire.Data.ID == "" {
		return out, fmt.Errorf("invalid VT upload response")
	}
	out.AnalysisID = wire.Data.ID
	return out, nil
}

// WaitAnalysis waits until VirusTotal has finished the analysis of an upload,
// or until ctx ends.
func (c Client) WaitAnalysis(ctx context.Context, id string, key credentials.Secret) error {
	interval := c.PollInterval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		done, e := c.analysisDone(ctx, id, key)
		if done || e != nil {
			return e
		}
	}
}

func (c Client) analysisDone(ctx context.Context, id string, key credentials.Secret) (bool, error) {
	req, e := c.request(ctx, "GET", "/api/v3/analyses/"+url.PathEscape(id), nil, key)
	if e != nil {
		return false, fmt.Errorf("VT request construction failed")
	}
	resp, e := c.client().Do(req)
	if e != nil {
		return false, fmt.Errorf("VT request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("VT HTTP status %d", resp.StatusCode)
	}
	var wire struct {
		Data struct {
			Attributes struct {
				Status string `json:"status"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&wire) != nil {
		return false, fmt.Errorf("invalid VT analysis response")
	}
	return wire.Data.Attributes.Status == "completed", nil
}

// uploadURL accepts only the configured provider origin; production requires HTTPS.
func (c Client) uploadURL(ctx context.Context, key credentials.Secret) (string, error) {
	req, e := c.request(ctx, "GET", "/api/v3/files/upload_url", nil, key)
	if e != nil {
		return "", fmt.Errorf("VT upload URL request failed")
	}
	resp, e := c.client().Do(req)
	if e != nil {
		return "", fmt.Errorf("VT upload URL request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("VT upload URL HTTP status %d", resp.StatusCode)
	}
	var wire struct {
		Data string `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&wire) != nil {
		return "", fmt.Errorf("invalid VT upload URL response")
	}
	u, e := url.Parse(wire.Data)
	base, be := url.Parse(c.base())
	if e != nil || be != nil || u.User != nil || u.Host != base.Host || u.Scheme != base.Scheme || u.Fragment != "" {
		return "", fmt.Errorf("untrusted VT upload URL")
	}
	if c.BaseURL == "" && (u.Scheme != "https" || u.Host != "www.virustotal.com") {
		return "", fmt.Errorf("untrusted VT upload URL")
	}
	return u.String(), nil
}

type PolicyResult struct {
	Status string       `json:"status"`
	Upload UploadResult `json:"upload"`
}

func (c Client) ExecutePolicy(ctx context.Context, mode, path string, key credentials.Secret) (PolicyResult, error) {
	switch mode {
	case "off":
		return PolicyResult{Status: "skipped_by_policy"}, nil
	case "if-available", "required":
	default:
		return PolicyResult{Status: "failed"}, fmt.Errorf("invalid VT policy")
	}
	if len(key) == 0 {
		if mode == "required" {
			return PolicyResult{Status: "failed"}, fmt.Errorf("VT policy requires credentials")
		}
		return PolicyResult{Status: "skipped_no_credentials"}, nil
	}
	u, e := c.Upload(ctx, path, key)
	if e != nil {
		return PolicyResult{Status: "failed"}, e
	}
	return PolicyResult{Status: "completed", Upload: u}, nil
}
