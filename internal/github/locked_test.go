package github

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const lockedTag = "federation-v1.2.3"

// lockedFixture publishes one package and returns the pin that a lock would hold
// for it.
func lockedFixture(t *testing.T) (*fixture, manifest.LockedPackage) {
	t.Helper()
	f := newFixture(t)
	f.attest("1.2.3", lockedTag, false, "memory-bridge")
	return f, manifest.LockedPackage{Release: lockedTag, URL: fixtureRepository + "/releases/download/" + lockedTag + "/" + EnvelopeName}
}

func TestResolveLockedUsesOnlyDownloads(t *testing.T) {
	f, pin := lockedFixture(t)
	// A token must not bring the API back.
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "test-token")
	f.noAPI = true
	client := f.client()
	resolved, err := client.ResolveLocked(t.Context(), bridge("1.2.3"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer resolved.Close()
	if want := []string{"/acme/game-mod/releases/download/" + lockedTag + "/" + EnvelopeName}; !slices.Equal(f.requests, want) {
		t.Fatalf("requests %q, want %q", f.requests, want)
	}
	f.noAPI = false
	online, err := client.ResolveTag(t.Context(), bridge("1.2.3"), lockedTag)
	if err != nil {
		t.Fatal(err)
	}
	defer online.Close()
	if resolved.RootSHA256 != online.RootSHA256 || resolved.ArchiveURL != online.ArchiveURL || resolved.ArchiveURL != pin.URL || resolved.Signer != online.Signer {
		t.Fatalf("locked %+v differs from API %+v", resolved, online)
	}
}

// Only the API reports where a tag points now. The lock already fixes the
// release manifest, so a moved tag changes nothing that a locked install reads.
func TestMovedTag(t *testing.T) {
	f, pin := lockedFixture(t)
	f.commit = strings.Repeat("b", 40)
	client := f.client()
	if _, err := client.ResolveTag(t.Context(), bridge("1.2.3"), lockedTag); err == nil || !strings.Contains(err.Error(), "the tag now names another commit") {
		t.Fatalf("moved tag: %v", err)
	}
	resolved, err := client.ResolveLocked(t.Context(), bridge("1.2.3"), pin)
	if err != nil {
		t.Fatal(err)
	}
	resolved.Close()
}

func TestResolveLockedPrivateRepository(t *testing.T) {
	f, pin := lockedFixture(t)
	f.requireToken = true // public downloads answer 404
	f.noAPI = true
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "test-token")
	_, err := f.client().ResolveLocked(t.Context(), bridge("1.2.3"), pin)
	if !errors.Is(err, errNotFound) || !strings.Contains(err.Error(), "private repositories are not supported") {
		t.Fatalf("got %v", err)
	}
}

func TestResolveLockedRejectsUnsafeTag(t *testing.T) {
	f, pin := lockedFixture(t)
	for _, tag := range []string{"", ".", ".."} {
		pin.Release = tag
		if _, err := f.client().ResolveLocked(t.Context(), bridge("1.2.3"), pin); err == nil {
			t.Fatalf("accepted tag %q", tag)
		}
	}
	if len(f.requests) != 0 {
		t.Fatalf("requests %q", f.requests)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The default addresses, without a network: github.com redirects each download
// to its asset storage, and neither may receive the credential.
func TestResolveLockedDefaultAddresses(t *testing.T) {
	f, pin := lockedFixture(t)
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "test-token")
	var requests []string
	client := &Client{Trust: f.trust(), HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		if r.Header.Get("Authorization") != "" {
			t.Errorf("credential sent to %s", r.URL.Host)
		}
		response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(f.files[1])), Request: r}
		if r.URL.Host == "github.com" {
			response.StatusCode = http.StatusFound
			response.Header.Set("Location", "https://release-assets.githubusercontent.com/file")
		}
		return response, nil
	})}}
	resolved, err := client.ResolveLocked(t.Context(), bridge("1.2.3"), pin)
	if err != nil {
		t.Fatal(err)
	}
	resolved.Close()
	if want := []string{pin.URL, "https://release-assets.githubusercontent.com/file"}; !slices.Equal(requests, want) {
		t.Fatalf("requests %q, want %q", requests, want)
	}
}

func TestRefusalMessages(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute).Truncate(time.Second)
	at := reset.Local().Format("2006-01-02 15:04 MST")
	limit := map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)}
	const denied = "access denied; set MOTORTOWN_GITHUB_TOKEN"
	for _, test := range []struct {
		name          string
		status        int
		headers       map[string]string
		token         string
		direct        bool
		want, without []string
	}{
		{name: "403 limit", status: 403, headers: limit,
			want:    []string{"hourly GitHub request limit for this network address is used up; it resets at " + at, "MOTORTOWN_GITHUB_TOKEN or run mtpm auth github"},
			without: []string{"access denied"}},
		{name: "429 limit", status: 429, headers: limit, want: []string{"this network address is used up; it resets at " + at}},
		{name: "limit of a token", status: 403, headers: limit, token: "test-token",
			want: []string{"limit for your token is used up; it resets at " + at}, without: []string{"network address", "MOTORTOWN_GITHUB_TOKEN"}},
		{name: "retry after", status: 429, headers: map[string]string{"Retry-After": reset.UTC().Format(http.TimeFormat)},
			want: []string{"refuses more requests from this network address for now; try again after " + at, "A token raises"}},
		{name: "retry after seconds", status: 403, headers: map[string]string{"Retry-After": "60"},
			want: []string{"try again after "}, without: []string{"access denied"}},
		{name: "limited download", status: 429, headers: map[string]string{"Retry-After": "60"}, direct: true,
			want: []string{"try again after "}, without: []string{"token"}},
		{name: "real 403", status: 403, headers: map[string]string{"X-RateLimit-Remaining": "41"}, want: []string{denied}, without: []string{"limit"}},
		{name: "401", status: 401, headers: limit, want: []string{denied}},
		{name: "bare 429", status: 429, want: []string{"GitHub HTTP status 429"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MOTORTOWN_GITHUB_TOKEN", test.token)
			client := &Client{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				header := http.Header{}
				for name, value := range test.headers {
					header.Set(name, value)
				}
				return &http.Response{StatusCode: test.status, Header: header, Body: http.NoBody, Request: r}, nil
			})}, APIBaseURL: "http://127.0.0.1:1"}
			s, err := client.session(fixtureRepository)
			if err != nil {
				t.Fatal(err)
			}
			if test.direct {
				s = s.downloads()
			}
			_, err = s.get(t.Context(), "/releases", "application/json", false)
			if err == nil {
				t.Fatal("accepted")
			}
			for _, text := range append(test.want, "HTTP status "+strconv.Itoa(test.status)) {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("missing %q in %q", text, err)
				}
			}
			for _, text := range test.without {
				if strings.Contains(err.Error(), text) {
					t.Errorf("unexpected %q in %q", text, err)
				}
			}
		})
	}
}
