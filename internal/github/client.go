// Package github resolves attested package releases through GitHub's REST API, and
// locked ones through plain release downloads.
package github

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
)

const (
	manifestAsset  = "release-manifest.json"
	maxMetadata    = 16 << 20
	maxAttestation = 1 << 20
	defaultAPI     = "https://api.github.com"
)

var errNotFound = errors.New("GitHub release resource not found; private repositories are not supported")

type credentialStore interface {
	Get(service, account string) ([]byte, error)
}

type release struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []asset `json:"assets"`
}

type asset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (r release) asset(name string) (asset, error) {
	var found asset
	for _, candidate := range r.Assets {
		if candidate.Name != name {
			continue
		}
		if found.ID != 0 || candidate.ID <= 0 {
			return asset{}, fmt.Errorf("invalid or duplicate GitHub asset %q", name)
		}
		found = candidate
	}
	if found.ID == 0 {
		return asset{}, fmt.Errorf("%w: asset %q", errNotFound, name)
	}
	return found, nil
}

type session struct {
	client    *http.Client
	baseURL   string
	apiOrigin *url.URL
	repoPath  string
	token     string
	// envToken says that token came from MOTORTOWN_GITHUB_TOKEN, not from the
	// credential store.
	envToken bool
	bundle   *zip.Reader
	// direct sessions read the public release downloads of github.com. They
	// never carry a credential and do not count against the REST API limit.
	direct bool
}

// downloads returns the session that reads the same repository without the REST
// API. An API at another address, such as a test server, serves both.
func (s session) downloads() session {
	if s.baseURL == defaultAPI {
		s.baseURL = "https://github.com"
		s.apiOrigin = &url.URL{Scheme: "https", Host: "github.com"}
	}
	s.repoPath = strings.TrimPrefix(s.repoPath, "/repos")
	s.token, s.direct = "", true
	return s
}

func (s session) get(ctx context.Context, endpoint, accept string, redirects bool) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+s.repoPath+endpoint, nil)
	if err != nil {
		return nil, errors.New("invalid GitHub API request")
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}

	client := *s.client
	client.Jar = nil
	previous := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !redirects || len(via) >= 10 {
			return errors.New("unexpected GitHub API redirect")
		}
		host := strings.ToLower(next.URL.Hostname())
		sameOrigin := next.URL.Scheme == s.apiOrigin.Scheme && strings.EqualFold(next.URL.Host, s.apiOrigin.Host)
		gitHubStorage := StorageURL(next.URL)
		localFixture := s.apiOrigin.Scheme == "http" && next.URL.Scheme == "http" && loopback(host)
		if next.URL.User != nil || (!sameOrigin && !gitHubStorage && !localFixture) {
			return errors.New("invalid GitHub asset redirect destination")
		}
		if previous != nil {
			if err := previous(next, via); err != nil {
				return err
			}
		}
		// The asset location is pre-authorized. Strip credentials even on a
		// same-origin redirect or a redirect back to the API.
		next.Header.Del("Authorization")
		return nil
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("GitHub HTTP request failed")
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		if err := s.rateLimit(response); err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusUnauthorized && s.token != "" {
			return nil, s.badToken()
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("GitHub HTTP status %d: access denied; set MOTORTOWN_GITHUB_TOKEN with repository Actions read permission and authorize repository/SSO access", response.StatusCode)
		}
		if response.StatusCode == http.StatusGone {
			return nil, errors.New("GitHub CI artifact expired or deleted; publish a durable release or rebuild and lock a new artifact")
		}
		if response.StatusCode == http.StatusNotFound {
			return nil, errNotFound
		}
		return nil, fmt.Errorf("GitHub HTTP status %d", response.StatusCode)
	}
	return response.Body, nil
}

// StorageURL reports whether GitHub keeps release assets at this address. Its
// downloads redirect there.
func StorageURL(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.Port() == "" && u.User == nil &&
		(host == "release-assets.githubusercontent.com" || host == "objects.githubusercontent.com" || host == "github-releases.githubusercontent.com" || strings.HasSuffix(host, ".blob.core.windows.net"))
}

// badToken explains a 401, which GitHub answers to a token it does not accept.
func (s session) badToken() error {
	source, remove := "stored by mtpm auth github", "run mtpm auth github logout"
	if s.envToken {
		source, remove = "in MOTORTOWN_GITHUB_TOKEN", "unset MOTORTOWN_GITHUB_TOKEN"
	}
	return fmt.Errorf("GitHub HTTP status %d: the token %s is invalid or expired. Installing a public release needs no token, so you can also %s", http.StatusUnauthorized, source, remove)
}

// rateLimit explains a refusal that only waiting or a token can lift. It returns
// nil for every other response.
func (s session) rateLimit(response *http.Response) error {
	if response.StatusCode != http.StatusForbidden && response.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	retry := response.Header.Get("Retry-After")
	exhausted := response.Header.Get("X-RateLimit-Remaining") == "0"
	if !exhausted && retry == "" {
		return nil
	}
	var until time.Time
	if seconds, err := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64); exhausted && err == nil && seconds > 0 {
		until = time.Unix(seconds, 0)
	} else if seconds, err := strconv.ParseInt(retry, 10, 32); err == nil && seconds >= 0 {
		until = time.Now().Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(retry); err == nil {
		until = date
	}
	who := "this network address"
	if s.token != "" {
		who = "your token"
	}
	message := fmt.Sprintf("GitHub HTTP status %d: ", response.StatusCode)
	if exhausted {
		message += "the hourly GitHub request limit for " + who + " is used up"
	} else {
		message += "GitHub refuses more requests from " + who + " for now"
	}
	if !until.IsZero() {
		when := until.Local().Format("2006-01-02 15:04 MST")
		if exhausted {
			message += "; it resets at " + when
		} else {
			message += "; try again after " + when
		}
	}
	// Direct downloads never use a token, so one would not help there.
	if s.token == "" && !s.direct {
		message += ". A token raises the limit: set MOTORTOWN_GITHUB_TOKEN or run mtpm auth github. Any valid token works for public repositories, without extra permissions"
	}
	return errors.New(message)
}

func (s session) json(ctx context.Context, endpoint string, target any) error {
	body, err := s.get(ctx, endpoint, "application/vnd.github+json", false)
	if err != nil {
		return err
	}
	defer body.Close()
	data, err := readLimited(body, maxMetadata)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func (s session) download(ctx context.Context, r release, name string) (io.ReadCloser, error) {
	if s.bundle != nil {
		return s.bundle.Open(name)
	}
	return s.asset(ctx, r, name)
}

// asset downloads one file attached to the release.
func (s session) asset(ctx context.Context, r release, name string) (io.ReadCloser, error) {
	if s.direct {
		return s.get(ctx, "/releases/download/"+url.PathEscape(r.Tag)+"/"+url.PathEscape(name), "application/octet-stream", true)
	}
	a, err := r.asset(name)
	if err != nil {
		return nil, err
	}
	return s.get(ctx, "/releases/assets/"+strconv.FormatInt(a.ID, 10), "application/octet-stream", true)
}

func (s session) bytes(ctx context.Context, r release, name string, limit int64) ([]byte, error) {
	body, err := s.download(ctx, r, name)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return readLimited(body, limit)
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("GitHub asset exceeds size limit")
	}
	return data, nil
}

func (c *Client) session(repository string) (session, error) {
	base := strings.TrimRight(c.APIBaseURL, "/")
	if base == "" {
		base = defaultAPI
	}
	origin, err := url.Parse(base)
	if err != nil || origin.Host == "" || origin.User != nil || origin.RawQuery != "" ||
		origin.ForceQuery || origin.Fragment != "" || (origin.Scheme != "https" &&
		(origin.Scheme != "http" || !loopback(origin.Hostname()))) {
		return session{}, errors.New("invalid GitHub API base URL")
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	token := os.Getenv("MOTORTOWN_GITHUB_TOKEN")
	envToken := token != ""
	if c.Credentials != nil && token == "" {
		value, err := c.Credentials.Get(credentials.ServiceGitHub, "default")
		if err != nil && !errors.Is(err, credentials.ErrNotFound) {
			return session{}, errors.New("GitHub credential store unavailable")
		}
		token = string(value)
	} else if c.Credentials == nil && token == "" && c.APIBaseURL == "" {
		// Public repositories can be read on hosts without a password store.
		value, _, _ := credentials.Resolve(credentials.ServiceGitHub, "default")
		token = string(value)
	}
	if token != "" && !loopback(origin.Hostname()) &&
		!(origin.Scheme == "https" && strings.EqualFold(origin.Host, "api.github.com")) {
		return session{}, errors.New("GitHub credentials require the GitHub API origin")
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return session{}, errors.New("invalid GitHub credential")
	}
	return session{
		token: token, envToken: envToken,
		client: client, baseURL: base, apiOrigin: origin,
		repoPath: "/repos/" + strings.TrimPrefix(repository, "https://github.com/"),
	}, nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}
