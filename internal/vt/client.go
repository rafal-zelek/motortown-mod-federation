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
	"net/http"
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
	State           State              `json:"state"`
	ArtifactSHA256  string             `json:"artifactSha256"`
	ReportID        string             `json:"reportId"`
	ReportTimestamp string             `json:"reportTimestamp"`
	Findings        []security.Finding `json:"findings"`
}
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

func (c Client) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 45 * time.Second}
}
func (c Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return "https://www.virustotal.com"
}
func (c Client) request(ctx context.Context, method, path string, body io.Reader, key credentials.Secret) (*http.Request, error) {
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
	var wire struct {
		Data struct {
			ID         string `json:"id"`
			Attributes struct {
				SHA256  string `json:"sha256"`
				Date    int64  `json:"last_analysis_date"`
				Results map[string]struct {
					Category string `json:"category"`
					Engine   string `json:"engine_name"`
					Version  string `json:"engine_version"`
					Result   string `json:"result"`
				} `json:"last_analysis_results"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&wire); e != nil {
		return out, fmt.Errorf("invalid VT response")
	}
	if wire.Data.ID != sha || wire.Data.Attributes.SHA256 != sha {
		return out, fmt.Errorf("VT response artifact identity mismatch")
	}
	if wire.Data.Attributes.Date <= 0 || wire.Data.Attributes.Results == nil {
		return out, fmt.Errorf("VT report unavailable")
	}
	out.ReportID = wire.Data.ID
	out.ReportTimestamp = time.Unix(wire.Data.Attributes.Date, 0).UTC().Format(time.RFC3339)
	out.State = Clean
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
	if st.Size() > 32<<20 {
		return out, fmt.Errorf("VT direct upload exceeds 32 MiB")
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, e := w.CreateFormFile("file", filepath.Base(path))
	if e != nil {
		return out, e
	}
	h := sha256.New()
	if _, e = io.Copy(io.MultiWriter(part, h), f); e != nil {
		return out, e
	}
	w.Close()
	out.ArtifactSHA256 = hex.EncodeToString(h.Sum(nil))
	req, e := c.request(ctx, "POST", "/api/v3/files", &body, key)
	if e != nil {
		return out, fmt.Errorf("VT upload request failed")
	}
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
