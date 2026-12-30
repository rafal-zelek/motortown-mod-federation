// Package attest verifies the GitHub artifact attestation of a release: that
// the release workflow of Federation signed it for the author's repository.
package attest

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	trustrootv1 "github.com/sigstore/protobuf-specs/gen/pb-go/trustroot/v1"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/theupdateframework/go-tuf/v2/metadata/fetcher"
	"google.golang.org/protobuf/encoding/protojson"
)

const (
	rootTarget  = "trusted_root.json"
	versionFile = "trusted_root.version.json"
	// maxRootSize bounds the files read from the state directory.
	maxRootSize = 5 << 20
	// refreshTimeout bounds a whole refresh, requestTimeout one request, so that
	// a firewall that drops packets does not hang an install.
	refreshTimeout = time.Minute
	requestTimeout = 15 * time.Second
)

// The embedded snapshot is only a starting point. To renew it, copy both files
// from the state directory of an installation that has just refreshed.
var (
	//go:embed sigstore/trusted_root.json
	embeddedRoot []byte
	//go:embed sigstore/trusted_root.version.json
	embeddedVersion []byte
)

// rootVersion orders trusted roots. The root file itself carries no version, so
// this is the version of the TUF targets metadata that listed it.
type rootVersion struct {
	TUFTargetsVersion int64  `json:"tufTargetsVersion"`
	SHA256            string `json:"sha256"`
}

// Roots finds the Sigstore trusted root of one installation.
type Roots struct {
	// Dir is where the last verified root is stored, such as .mtpm/sigstore.
	// Empty means that nothing is stored.
	Dir string
	// ReadOnly uses the root in Dir, but does not store a newer one there.
	ReadOnly bool
	// Override is the path of a root to use instead of all others. It disables
	// the refresh.
	Override string
	// Offline forbids network access, as in install --locked.
	Offline bool

	// Source replaces Sigstore's public instance in tests.
	Source *Source
}

// Source is a TUF repository and what the binary knows of it.
type Source struct {
	Mirror   string
	TUFRoot  []byte
	Embedded []byte
	Version  int64
}

func (r Roots) source() (Source, error) {
	if r.Source != nil {
		return *r.Source, nil
	}
	embedded, err := checkedSnapshot(embeddedRoot, embeddedVersion)
	return Source{Mirror: tuf.DefaultMirror, TUFRoot: tuf.DefaultRoot(), Embedded: embedded.data, Version: embedded.version}, err
}

type snapshot struct {
	data    []byte
	version int64
}

// TrustedRoot is the root chosen by Roots.Open.
type TrustedRoot struct {
	material *root.TrustedRoot
	// skipped counts entries that this version cannot read.
	skipped    int
	override   string
	offline    bool
	host       string
	refreshErr error
	storeErr   error
	// replaced is the version that a stored root claimed, if Sigstore had no such
	// version and its root took that place.
	replaced int64
}

// errOlder means that a mirror offers less than the binary itself holds.
var errOlder = errors.New("it is out of date")

// Open returns the newest of the stored and the embedded trusted root. Unless
// Offline is set, it first refreshes the stored one from Sigstore's TUF
// repository. A failed refresh is not an error: what the last known root covers
// still verifies, and Verify names the refresh if it does not.
//
// Only the embedded root is an anchor. The version of a stored root is that
// file's own word, so it is no reason to refuse what Sigstore offers now: a
// planted file could claim a version that Sigstore never reaches, and stay.
func (r Roots) Open(ctx context.Context) (*TrustedRoot, error) {
	if r.Override != "" {
		data, err := readRootFile(r.Override)
		if err != nil {
			return nil, fmt.Errorf("read trusted root: %w", err)
		}
		material, skipped, err := parseRoot(data)
		if err != nil {
			return nil, fmt.Errorf("trusted root %s: %w", r.Override, err)
		}
		return &TrustedRoot{material: material, skipped: skipped, override: r.Override}, nil
	}
	source, err := r.source()
	if err != nil {
		return nil, err
	}
	mirror, err := url.Parse(source.Mirror)
	if err != nil {
		return nil, err
	}
	best := snapshot{data: source.Embedded, version: source.Version}
	if stored, err := r.stored(); err == nil && stored.version >= best.version {
		best = stored
	}
	claimed := best.version
	result := &TrustedRoot{offline: r.Offline, host: mirror.Hostname()}
	if !r.Offline {
		fresh, err := source.refresh(ctx)
		if err == nil {
			best = fresh
			if fresh.version < claimed {
				result.replaced = claimed
			}
			if r.Dir != "" && !r.ReadOnly {
				result.storeErr = r.store(fresh)
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errOlder) && claimed > source.Version {
			return nil, &rootError{fmt.Sprintf("the Sigstore root in %s claims version %d, which %s does not confirm; delete that folder and try again",
				r.Dir, claimed, result.host), err}
		}
		result.refreshErr = err
	}
	result.material, result.skipped, err = parseRoot(best.data)
	if err != nil {
		return nil, fmt.Errorf("sigstore trusted root: %w", err)
	}
	return result, nil
}

func checkedSnapshot(data, versionData []byte) (snapshot, error) {
	var version rootVersion
	if err := json.Unmarshal(versionData, &version); err != nil {
		return snapshot{}, fmt.Errorf("sigstore trusted root version: %w", err)
	}
	if version.SHA256 != sha256Hex(data) {
		return snapshot{}, errors.New("sigstore trusted root does not match its version file")
	}
	return snapshot{data: data, version: version.TUFTargetsVersion}, nil
}

// stored reads the root that an earlier refresh verified. Its TUF metadata
// expires within days, but that limits only what a refresh accepts, never the
// use of this file.
func (r Roots) stored() (snapshot, error) {
	if r.Dir == "" {
		return snapshot{}, fs.ErrNotExist
	}
	data, err := readRootFile(filepath.Join(r.Dir, rootTarget))
	if err != nil {
		return snapshot{}, err
	}
	version, err := readRootFile(filepath.Join(r.Dir, versionFile))
	if err != nil {
		return snapshot{}, err
	}
	stored, err := checkedSnapshot(data, version)
	if err != nil {
		return snapshot{}, err
	}
	_, _, err = parseRoot(data)
	return stored, err
}

// store writes the version file last. A root without a matching version file is
// ignored until the next refresh.
func (r Roots) store(s snapshot) error {
	if current, err := r.stored(); err == nil && current.version == s.version && string(current.data) == string(s.data) {
		return nil
	}
	version, err := json.Marshal(rootVersion{TUFTargetsVersion: s.version, SHA256: sha256Hex(s.data)})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(r.Dir, rootTarget), s.data); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(r.Dir, versionFile), append(version, '\n')); err != nil {
		return err
	}
	return nil
}

// refresh downloads the current root through TUF. The client starts from the
// TUF root in the binary and follows every rotation since, so an expired TUF
// root in an old binary still works. TUF metadata is not kept between runs, so
// the version in the binary is the protection against a rollback.
func (s Source) refresh(ctx context.Context) (snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	cache, err := os.MkdirTemp("", "mtpm-tuf-*")
	if err != nil {
		return snapshot{}, err
	}
	defer os.RemoveAll(cache)
	client, err := tuf.New(&tuf.Options{
		Root: s.TUFRoot, RepositoryBaseURL: s.Mirror, CachePath: cache, Fetcher: newFetcher(ctx),
	})
	if err != nil {
		return snapshot{}, err
	}
	data, err := client.GetTarget(rootTarget)
	if err != nil {
		return snapshot{}, err
	}
	// The client writes targets.json only after it has verified it.
	raw, err := os.ReadFile(filepath.Join(cache, tuf.URLToPath(s.Mirror), "targets.json"))
	if err != nil {
		return snapshot{}, err
	}
	var targets struct {
		Signed struct {
			Version int64 `json:"version"`
		} `json:"signed"`
	}
	if err := json.Unmarshal(raw, &targets); err != nil {
		return snapshot{}, err
	}
	if targets.Signed.Version < s.Version {
		return snapshot{}, fmt.Errorf("%w: it offers version %d, older than the built-in version %d", errOlder, targets.Signed.Version, s.Version)
	}
	if _, _, err := parseRoot(data); err != nil {
		return snapshot{}, err
	}
	return snapshot{data: data, version: targets.Signed.Version}, nil
}

// contextFetcher binds downloads to a context, which the Sigstore client does
// not pass on.
type contextFetcher struct {
	*fetcher.DefaultFetcher
	ctx context.Context
}

func newFetcher(ctx context.Context) contextFetcher {
	f := fetcher.NewDefaultFetcher()
	f.SetHTTPClient(&http.Client{
		Timeout: requestTimeout,
		// Only the named host may be contacted, so that one firewall rule is enough.
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if next.URL.Host != via[0].URL.Host || next.URL.Scheme != via[0].URL.Scheme || len(via) >= 10 {
				return errors.New("unexpected redirect to another host")
			}
			return nil
		},
	})
	return contextFetcher{f, ctx}
}

func (f contextFetcher) DownloadFile(url string, limit int64, _ time.Duration) ([]byte, error) {
	return f.DownloadFileContext(f.ctx, url, limit)
}

func (f contextFetcher) DownloadFileContext(_ context.Context, url string, limit int64) ([]byte, error) {
	return f.DefaultFetcher.DownloadFileContext(f.ctx, url, limit)
}

// parseRoot reads a trusted root and leaves out entries that this version does
// not understand, such as a log with a new key type. sigstore-go rejects the
// whole file for one such entry, which would stop an old mtpm from using the
// others. Leaving an entry out can only make verification stricter.
func parseRoot(data []byte) (*root.TrustedRoot, int, error) {
	var pb trustrootv1.TrustedRoot
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, &pb); err != nil {
		return nil, 0, err
	}
	skipped := 0
	pb.Tlogs = readable(pb.Tlogs, &skipped, func(log *trustrootv1.TransparencyLogInstance) error {
		_, err := root.ParseTransparencyLogs([]*trustrootv1.TransparencyLogInstance{log})
		return err
	})
	pb.Ctlogs = readable(pb.Ctlogs, &skipped, func(log *trustrootv1.TransparencyLogInstance) error {
		_, err := root.ParseTransparencyLogs([]*trustrootv1.TransparencyLogInstance{log})
		return err
	})
	pb.CertificateAuthorities = readable(pb.CertificateAuthorities, &skipped, func(ca *trustrootv1.CertificateAuthority) error {
		_, err := root.ParseCertificateAuthority(ca)
		return err
	})
	pb.TimestampAuthorities = readable(pb.TimestampAuthorities, &skipped, func(ca *trustrootv1.CertificateAuthority) error {
		_, err := root.ParseTimestampingAuthority(ca)
		return err
	})
	if len(pb.Tlogs) == 0 || len(pb.Ctlogs) == 0 || len(pb.CertificateAuthorities) == 0 {
		return nil, 0, errors.New("no usable certificate authority or log in the trusted root")
	}
	material, err := root.NewTrustedRootFromProtobuf(&pb)
	return material, skipped, err
}

func readable[T any](items []T, skipped *int, parse func(T) error) []T {
	var kept []T
	for _, item := range items {
		if parse(item) != nil {
			*skipped++
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func readRootFile(name string) ([]byte, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRootSize {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("not a regular file of a sane size")}
	}
	return os.ReadFile(name)
}

func writeAtomic(name string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
