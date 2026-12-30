package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
)

const (
	rawHost     = "raw.githubusercontent.com"
	releaseHost = "github.com"
	// maxRelease bounds a release, which is kept in memory from the check to the
	// extraction.
	maxRelease = 256 << 20
	// maxChange bounds all releases of one change together, dependencies included.
	// They are in memory at the same time, and none is verified yet: what the
	// first one claims decides how many more are downloaded.
	maxChange = 512 << 20
)

type fetcher struct {
	http *http.Client
	// stall ends a download that sends nothing for so long.
	stall time.Duration
}

func newFetcher(base *http.Client) fetcher {
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Only a release download redirects: to the new name of a renamed
		// repository, and to GitHub's storage.
		host := strings.ToLower(req.URL.Host)
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil ||
			via[0].URL.Host != releaseHost || host != releaseHost && !github.StorageURL(req.URL) {
			return errRedirect
		}
		return nil
	}}
	if base != nil {
		client.Transport = base.Transport
	}
	return fetcher{client, 30 * time.Second}
}

var (
	errRedirect = errors.New("unexpected redirect")
	errTooLarge = errors.New("the file is too large")
)

type response struct {
	data      []byte
	etag      string
	unchanged bool
}

// get downloads a file. A failure to connect is KindOffline, anything later is
// KindDownloadFailed with the HTTP status, if there is one.
func (f fetcher) get(ctx context.Context, address string, limit int64, etag string, progress func(done, total int64)) (response, error) {
	var none response
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host != rawHost && parsed.Host != releaseHost {
		return none, &Error{Kind: KindFailed, Err: fmt.Errorf("refusing to contact %q", address)}
	}
	stalled := errors.New("the server stopped sending")
	inner, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(f.stall, func() { cancel(stalled) })
	defer timer.Stop()
	fail := func(kind Kind, status int, err error) error {
		if canceled := canceled(ctx); canceled != nil {
			return canceled
		}
		return &Error{Kind: kind, Host: parsed.Host, HTTPStatus: status, Err: err}
	}
	req, err := http.NewRequestWithContext(inner, http.MethodGet, address, nil)
	if err != nil {
		return none, fail(KindFailed, 0, err)
	}
	req.Header.Set("User-Agent", "motortown-mod-federation")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := f.http.Do(req)
	if errors.Is(err, errRedirect) {
		return none, fail(KindDownloadFailed, 0, err)
	}
	if err != nil {
		return none, fail(KindOffline, 0, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && etag != "" {
		return response{etag: etag, unchanged: true}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return none, fail(KindDownloadFailed, resp.StatusCode, fmt.Errorf("HTTP %s", resp.Status))
	}
	total := max(resp.ContentLength, 0)
	if total > limit {
		return none, fail(KindInvalid, 0, fmt.Errorf("%w: %d bytes, at most %d are allowed", errTooLarge, total, limit))
	}
	body := io.LimitReader(resp.Body, limit+1)
	data := make([]byte, 0, total+1)
	for {
		if len(data) == cap(data) {
			data = slices.Grow(data, 32<<10)
		}
		n, err := body.Read(data[len(data):min(cap(data), len(data)+64<<10)])
		data = data[:len(data)+n]
		if n > 0 {
			timer.Reset(f.stall)
			if progress != nil {
				progress(int64(len(data)), total)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			if cause := context.Cause(inner); cause != nil {
				err = cause
			}
			return none, fail(KindDownloadFailed, 0, err)
		}
	}
	if int64(len(data)) > limit {
		return none, fail(KindInvalid, 0, fmt.Errorf("%w: more than %d bytes", errTooLarge, limit))
	}
	return response{data: data, etag: resp.Header.Get("ETag")}, nil
}

// cache keeps downloads by their address. It is only an optimisation: failures
// to write are ignored, and damaged entries do not exist.
type cache struct {
	mu    sync.Mutex
	dir   string
	limit int64
}

type cached struct {
	URL     string    `json:"url"`
	ETag    string    `json:"etag,omitempty"`
	SHA256  string    `json:"sha256"`
	Checked time.Time `json:"checked"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c *cache) file(address, extension string) string {
	return filepath.Join(c.dir, digest([]byte(address))+extension)
}

func (c *cache) load(address string) ([]byte, cached, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var entry cached
	raw, err := os.ReadFile(c.file(address, ".json"))
	if err != nil || json.Unmarshal(raw, &entry) != nil || entry.URL != address {
		return nil, cached{}, false
	}
	data, err := os.ReadFile(c.file(address, ".bin"))
	if err != nil || digest(data) != entry.SHA256 {
		return nil, cached{}, false
	}
	return data, entry, true
}

func (c *cache) store(address, etag string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if int64(len(data)) > c.limit || os.MkdirAll(c.dir, 0700) != nil {
		return
	}
	if replaceFile(c.file(address, ".bin"), data) == nil {
		c.describe(cached{address, etag, digest(data), time.Now().UTC()})
	}
	c.prune(address)
}

// touch records that the server confirmed the entry.
func (c *cache) touch(entry cached) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.Checked = time.Now().UTC()
	c.describe(entry)
}

func (c *cache) describe(entry cached) {
	if raw, err := json.Marshal(entry); err == nil {
		_ = replaceFile(c.file(entry.URL, ".json"), raw)
	}
}

func (c *cache) remove(address string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = os.Remove(c.file(address, ".json"))
	_ = os.Remove(c.file(address, ".bin"))
}

// prune deletes the entries that were not confirmed for the longest time.
func (c *cache) prune(keep string) {
	type item struct {
		base string
		size int64
		used time.Time
	}
	var items []item
	var total int64
	names, _ := filepath.Glob(filepath.Join(c.dir, "*.bin"))
	for _, name := range names {
		base := strings.TrimSuffix(name, ".bin")
		info, err := os.Stat(name)
		if err != nil {
			continue
		}
		used := info.ModTime()
		if described, err := os.Stat(base + ".json"); err == nil {
			used = described.ModTime()
		}
		total += info.Size()
		if base+".bin" != c.file(keep, ".bin") {
			items = append(items, item{base, info.Size(), used})
		}
	}
	slices.SortFunc(items, func(a, b item) int { return a.used.Compare(b.used) })
	for _, old := range items {
		if total <= c.limit {
			return
		}
		_ = os.Remove(old.base + ".json")
		_ = os.Remove(old.base + ".bin")
		total -= old.size
	}
}

func replaceFile(name string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(name), "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}
