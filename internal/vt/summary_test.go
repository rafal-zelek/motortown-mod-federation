package vt

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
)

func TestSummary(t *testing.T) {
	sha := strings.Repeat("a", 64)
	finding := func(engine string) security.Finding { return security.Finding{Engine: engine} }
	for _, test := range []struct {
		engines  int
		findings []security.Finding
		want     string
	}{
		{70, nil, "0 of 70 engines flag"},
		{70, []security.Finding{finding("A")}, "1 of 70 engines flags"},
		{70, []security.Finding{finding("A"), finding("B"), finding("B")}, "2 of 70 engines flag"},
		{0, nil, "no engines flag"},
		{0, []security.Finding{finding("A")}, "1 engine flags"},
		{1, []security.Finding{finding("A"), finding("B")}, "2 engines flag"},
	} {
		report := VTReport{State: Clean, ArtifactSHA256: sha, ReportTimestamp: "2026-12-29T23:59:00Z", Engines: test.engines, Findings: test.findings}
		want := "VirusTotal: " + test.want + " this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/" + sha
		if got := report.Summary(); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	for _, report := range []VTReport{{State: Clean}, {State: Absent, ReportTimestamp: "2026-12-29T00:00:00Z"}} {
		if report.Conclusive() {
			t.Errorf("conclusive: %+v", report)
		}
	}
}

func TestWaitAnalysis(t *testing.T) {
	answers := []string{"429", "queued", "in-progress", "completed"}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v3/analyses/a%2Fb==" {
			t.Errorf("path %s", r.URL.EscapedPath())
		}
		answer := answers[min(calls, len(answers)-1)]
		calls++
		if answer == "429" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprintf(w, `{"data":{"attributes":{"status":%q}}}`, answer)
	}))
	defer server.Close()
	client := Client{BaseURL: server.URL, PollInterval: time.Millisecond}
	if err := client.WaitAnalysis(t.Context(), "a/b==", credentials.Secret("key")); err != nil || calls != 4 {
		t.Fatalf("%d calls, %v", calls, err)
	}
	answers = []string{"queued"}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := client.WaitAnalysis(ctx, "a/b==", credentials.Secret("key")); err == nil {
		t.Fatal("waited for an analysis that never finishes")
	}
}
