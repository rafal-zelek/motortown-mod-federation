package vt

import (
	"context"
	"fmt"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectStates(t *testing.T) {
	sha := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		state   State
		wantErr bool
	}{{"unauthorized", 401, "", Unavailable, true}, {"rate", 429, "", Unavailable, true}, {"absent", 404, "", Absent, false}, {"malformed", 200, `{}`, Unavailable, true}, {"mismatch", 200, fmt.Sprintf(`{"data":{"id":"other","attributes":{"sha256":%q}}}`, sha), Unavailable, true}, {"clean", 200, fmt.Sprintf(`{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":1,"last_analysis_stats":{"undetected":1},"last_analysis_results":{"E":{"category":"undetected","engine_name":"E"}}}}}`, sha, sha), Clean, false}, {"findings", 200, fmt.Sprintf(`{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":1,"last_analysis_stats":{"malicious":1},"last_analysis_results":{"E":{"category":"malicious","engine_name":"E","engine_version":"1","result":"Trojan"}}}}}`, sha, sha), Findings, false}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v3/files/"+sha {
					t.Error("path")
				}
				if r.Header.Get("x-apikey") != "fixture" {
					t.Error("key")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			r, e := (Client{BaseURL: srv.URL}).GetFile(context.Background(), sha, credentials.Secret("fixture"))
			if (e != nil) != tc.wantErr || r.State != tc.state {
				t.Fatalf("state=%s err=%v", r.State, e)
			}
		})
	}
	r, e := (Client{}).GetFile(context.Background(), sha, nil)
	if e != nil || r.State != NoCredential {
		t.Fatal("no credential")
	}
}
func TestUploadPolicy(t *testing.T) {
	c := Client{}
	r, e := c.ExecutePolicy(context.Background(), "if-available", "absent", nil)
	if e != nil || r.Status != "skipped_no_credentials" {
		t.Fatal(r, e)
	}
	if _, e = c.ExecutePolicy(context.Background(), "required", "absent", nil); e == nil {
		t.Fatal("required")
	}
	r, e = c.ExecutePolicy(context.Background(), "off", "absent", credentials.Secret("fixture"))
	if e != nil || r.Status != "skipped_by_policy" {
		t.Fatal("off")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v3/files" {
			t.Error("upload request")
		}
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			t.Error(e)
		}
		fmt.Fprint(w, `{"data":{"id":"analysis-fixture"}}`)
	}))
	defer srv.Close()
	p := filepath.Join(t.TempDir(), "artifact.zip")
	os.WriteFile(p, []byte("fixture"), 0600)
	r, e = (Client{BaseURL: srv.URL}).ExecutePolicy(context.Background(), "required", p, credentials.Secret("fixture"))
	if e != nil || r.Status != "completed" || r.Upload.AnalysisID != "analysis-fixture" {
		t.Fatal(r, e)
	}
}

func TestLargeUploadAndRedirectProtection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "large.zip")
	f, e := os.Create(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate((32 << 20) + 1); e != nil {
		t.Fatal(e)
	}
	f.Close()
	var srv *httptest.Server
	uploaded := false
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/files/upload_url":
			fmt.Fprintf(w, `{"data":%q}`, srv.URL+"/large")
		case "/large":
			uploaded = true
			if r.Header.Get("x-apikey") != "fixture" {
				t.Error("missing key")
			}
			io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, `{"data":{"id":"large-analysis"}}`)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	r, e := (Client{BaseURL: srv.URL}).Upload(context.Background(), p, credentials.Secret("fixture"))
	if e != nil || r.AnalysisID != "large-analysis" || !uploaded {
		t.Fatal(r, e)
	}
	leaked := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer evil.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, evil.URL, http.StatusFound) }))
	defer redirect.Close()
	if _, e = (Client{BaseURL: redirect.URL}).GetFile(context.Background(), strings.Repeat("a", 64), credentials.Secret("fixture")); e == nil {
		t.Fatal("redirect accepted")
	}
	if leaked {
		t.Fatal("followed credential redirect")
	}
	untrusted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"data":%q}`, evil.URL+"/upload") }))
	defer untrusted.Close()
	if _, e = (Client{BaseURL: untrusted.URL}).Upload(context.Background(), p, credentials.Secret("fixture")); e == nil {
		t.Fatal("accepted foreign upload URL")
	}
	if leaked {
		t.Fatal("foreign upload contacted")
	}
}

func TestReportCannotClaimCleanFromInconclusiveOrInconsistentData(t *testing.T) {
	sha := strings.Repeat("a", 64)
	for _, attrs := range []string{
		`"last_analysis_stats":{},"last_analysis_results":{}`,
		`"last_analysis_stats":{"timeout":1},"last_analysis_results":{"E":{"category":"timeout","engine_name":"E"}}`,
		`"last_analysis_stats":{"malicious":1},"last_analysis_results":{"E":{"category":"undetected","engine_name":"E"}}`,
		`"last_analysis_stats":{"undetected":-1},"last_analysis_results":{"E":{"category":"undetected","engine_name":"E"}}`,
		`"last_analysis_results":{"E":{"category":"undetected","engine_name":"E"}}`,
	} {
		body := fmt.Sprintf(`{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":1,%s}}}`, sha, sha, attrs)
		r, e := ParseReport(strings.NewReader(body), "")
		if e == nil || r.State != Unavailable {
			t.Fatalf("accepted inconclusive report: %s %v", body, e)
		}
	}
	body := fmt.Sprintf(`{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":1,"last_analysis_stats":{"undetected":1},"last_analysis_results":{"E":{"category":"undetected","engine_name":"E"}}}}}`, sha, sha)
	r, e := ParseReport(strings.NewReader(body), "")
	if e != nil || r.State != Clean || r.ArtifactSHA256 != sha {
		t.Fatal(r, e)
	}
}
