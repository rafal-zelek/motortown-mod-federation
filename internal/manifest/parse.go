package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Masterminds/semver/v3"
	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/canonical"
	"github.com/rafal-zelek/motortown-mod-federation/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/unicode/norm"
)

var compiledSchemas sync.Map

func validateSchema(name string, document any) error {
	compiled, ok := compiledSchemas.Load(name)
	if !ok {
		f, err := schemas.Files.Open(name + ".schema.json")
		if err != nil {
			return err
		}
		defer f.Close()
		schema, err := jsonschema.UnmarshalJSON(f)
		if err != nil {
			return err
		}
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource(name+".schema.json", schema); err != nil {
			return err
		}
		compiled, err = compiler.Compile(name + ".schema.json")
		if err != nil {
			return err
		}
		compiled, _ = compiledSchemas.LoadOrStore(name, compiled)
	}
	if err := compiled.(*jsonschema.Schema).Validate(document); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func parseTOML[T any](data []byte, name string) (T, error) {
	var result T

	// The typed decoder preserves TOML integers and booleans. The untyped
	// document preserves field presence for schema validation.
	var fields map[string]any
	if err := toml.Unmarshal(data, &fields); err != nil {
		return result, err
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return result, fmt.Errorf("%s: %w", name, err)
	}
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		return result, err
	}
	if err := validateSchema(name, document); err != nil {
		return result, err
	}
	decoder := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		if detail, ok := err.(*toml.StrictMissingError); ok {
			return result, fmt.Errorf("%s: %s", name, detail.String())
		}
		return result, fmt.Errorf("%s: %w", name, err)
	}
	return result, nil
}

// rejectRuntimeKey explains a removed [runtime] key before the schema reports
// it as an unknown property. Syntax errors are left to the parser.
func rejectRuntimeKey(data []byte, key, message string) error {
	var fields struct {
		Runtime map[string]any `toml:"runtime"`
	}
	if toml.Unmarshal(data, &fields) != nil {
		return nil
	}
	if _, exists := fields.Runtime[key]; exists {
		return fmt.Errorf("%s", message)
	}
	return nil
}

func ParseProject(data []byte) (Project, error) {
	if err := rejectRuntimeKey(data, "dev", "motortown.toml: [runtime] dev is no longer supported; remove it and set [runtime] hot_reload = true or false (default false)"); err != nil {
		return Project{}, err
	}
	project, err := parseTOML[Project](data, "motortown.toml")
	if err != nil {
		return project, err
	}
	if err = validateTarget(project.Target); err != nil {
		return project, err
	}
	if project.Source.Repository != "" {
		if err := validateRepository(project.Source.Repository); err != nil {
			return project, fmt.Errorf("source.repository: %w", err)
		}
	}
	if len(project.Dependencies) > 0 && project.Source.Repository == "" {
		for id, dep := range project.Dependencies {
			if dep.Source == "" && dep.Dev == "" {
				return project, fmt.Errorf("dependencies.%s.source: source is required without default repository", id)
			}
		}
	}
	for id, dep := range project.Dependencies {
		if dep.Dev != "" {
			if dep.Version != "" || dep.Source != "" || dep.PackagePath != "" || dep.Asset != "" || dep.Commit != "" {
				return project, fmt.Errorf("dependencies.%s: dev names a working copy, so version, source, package_path, asset and commit do not belong next to it", id)
			}
			if err := ValidateReplaces(dep.KeepReplaced); err != nil {
				return project, fmt.Errorf("dependencies.%s.keep_replaced%w", id, err)
			}
			continue
		}
		if dep.Build != "" {
			return project, fmt.Errorf("dependencies.%s.build: only next to dev", id)
		}
		if dep.Commit != "" && !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(dep.Commit) {
			return project, fmt.Errorf("dependencies.%s.commit: full lowercase commit SHA required", id)
		}
		if err := ValidateExactVersion(dep.Version); err != nil {
			return project, fmt.Errorf("dependencies.%s.version: %w", id, err)
		}
		if dep.Source != "" {
			if err := validateRepository(dep.Source); err != nil {
				return project, fmt.Errorf("dependencies.%s.source: %w", id, err)
			}
		}
		if dep.PackagePath != "" {
			if err := validatePackagePath(dep.PackagePath); err != nil {
				return project, fmt.Errorf("dependencies.%s.package_path: %w", id, err)
			}
		}
		if dep.Asset != "" {
			if err := validateAsset(dep.Asset); err != nil {
				return project, fmt.Errorf("dependencies.%s.asset: %w", id, err)
			}
		}
		if err := ValidateReplaces(dep.KeepReplaced); err != nil {
			return project, fmt.Errorf("dependencies.%s.keep_replaced%w", id, err)
		}
	}
	return project, nil
}

// ErrOldLock marks a lock from the time when authors signed releases with their
// own keys. It says nothing about who attested a release.
var ErrOldLock = errors.New("written by an older mtpm, before GitHub attestations. Run mtpm install once without --locked and keep the new lock file")

func signedWithAuthorKeys(data []byte) bool {
	var old struct {
		Policy  any `toml:"trust_policy_revision"`
		Package []struct {
			Key any `toml:"signature_key"`
		} `toml:"package"`
	}
	if toml.Unmarshal(data, &old) != nil {
		return false
	}
	if old.Policy != nil {
		return true
	}
	for _, pkg := range old.Package {
		if pkg.Key != nil {
			return true
		}
	}
	return false
}

var (
	repositoryID   = regexp.MustCompile(`^[1-9][0-9]*$`)
	signerWorkflow = regexp.MustCompile(`^[^@\s]+/\.github/workflows/[^@\s]+@refs/tags/\S+$`)
	commitSHA      = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func ParseLock(data []byte) (Lock, error) {
	if signedWithAuthorKeys(data) {
		return Lock{}, ErrOldLock
	}
	if err := rejectRuntimeKey(data, "flavor", "motortown.lock: runtime.flavor is no longer supported; delete the lockfile and run install without --locked"); err != nil {
		return Lock{}, err
	}
	lock, err := parseTOML[Lock](data, "motortown.lock")
	if err != nil {
		return lock, err
	}
	if err = validateTarget(lock.Target); err != nil {
		return lock, err
	}
	if lock.Runtime != nil {
		if err := ValidateExactVersion(lock.Runtime.Version); err != nil {
			return lock, fmt.Errorf("runtime.version: %w", err)
		}
		if err := ValidateExactVersion(lock.Runtime.VendorVersion); err != nil {
			return lock, fmt.Errorf("runtime.vendor_version: %w", err)
		}
		if lock.Target.ModLoaderVersion != lock.Runtime.Version {
			return lock, fmt.Errorf("runtime.version differs from target.mod_loader_version")
		}
	}
	seen := map[string]string{}
	for index, p := range lock.Packages {
		field := fmt.Sprintf("package[%d]", index)
		if _, exists := seen[p.ID]; exists {
			return lock, fmt.Errorf("%s.id: duplicate package %q", field, p.ID)
		}
		seen[p.ID] = p.Version
		if err := ValidateReplaces(p.Replaces); err != nil {
			return lock, fmt.Errorf("%s.replaces%w", field, err)
		}
		if err := ValidateReplaces(p.KeepReplaced); err != nil {
			return lock, fmt.Errorf("%s.keep_replaced%w", field, err)
		}
		if err := validateRepository(p.Source); err != nil {
			return lock, fmt.Errorf("%s.source: %w", field, err)
		}
		if !repositoryID.MatchString(p.SourceRepositoryID) {
			return lock, fmt.Errorf("%s.source_repository_id: expected GitHub's repository ID", field)
		}
		if !signerWorkflow.MatchString(p.SignerWorkflow) {
			return lock, fmt.Errorf("%s.signer_workflow: expected owner/repository/.github/workflows/file@refs/tags/tag", field)
		}
		if !commitSHA.MatchString(p.SignerDigest) {
			return lock, fmt.Errorf("%s.signer_digest: expected a full commit SHA", field)
		}
		if err := ValidateExactVersion(p.Version); err != nil {
			return lock, fmt.Errorf("%s.version: %w", field, err)
		}
		if err := ValidateReleaseTag(p.Release); err != nil {
			return lock, fmt.Errorf("%s.release: %w", field, err)
		}
		if err := validateAsset(p.Asset); err != nil {
			return lock, fmt.Errorf("%s.asset: %w", field, err)
		}
		if p.PackagePath != "" {
			if err := validatePackagePath(p.PackagePath); err != nil {
				return lock, fmt.Errorf("%s.package_path: %w", field, err)
			}
		}
		parsed, err := url.Parse(p.URL)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Host != "github.com" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return lock, fmt.Errorf("%s.url: expected an HTTPS GitHub release asset", field)
		}
		repo, releaseAsset, _ := strings.Cut(strings.TrimPrefix(parsed.Path, "/"), "/releases/download/")
		validRelease := strings.EqualFold(repo, repositoryName(p.Source)) && releaseAsset == p.Release+"/mtmod-federation.zip"
		actionRepo, artifactID, actionURL := strings.Cut(strings.TrimPrefix(parsed.Path, "/"), "/actions/artifacts/")
		validSnapshot := actionURL && strings.EqualFold(actionRepo, repositoryName(p.Source)) && regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(artifactID) && regexp.MustCompile(`^ci-[0-9a-f]{40}$`).MatchString(p.Release)
		if !validRelease && !validSnapshot {
			return lock, fmt.Errorf("%s.url: release asset path does not match package pin", field)
		}
	}
	for index, p := range lock.Packages {
		field := fmt.Sprintf("package[%d]", index)
		for _, dep := range p.DependsOn {
			id, version, ok := strings.Cut(dep, "@")
			if !ok || !packageID.MatchString(id) || ValidateExactVersion(version) != nil {
				return lock, fmt.Errorf("%s.depends_on: expected package-id@exact-version, got %q", field, dep)
			}
			if id == p.ID || seen[id] != version {
				return lock, fmt.Errorf("%s.depends_on: invalid dependency pin %q", field, dep)
			}
		}
	}
	return lock, nil
}

func ParsePackage(data []byte) (PackageManifest, error) {
	pkg, err := parseTOML[PackageManifest](data, "mod.toml")
	if err != nil {
		return pkg, err
	}
	if err := validatePackage(pkg); err != nil {
		return pkg, err
	}
	return pkg, nil
}

func CanonicalPackage(pkg PackageManifest) ([]byte, error) {
	data, err := toml.Marshal(pkg)
	if err != nil {
		return nil, err
	}
	if _, err := ParsePackage(data); err != nil {
		return nil, err
	}
	return data, nil
}

func ParseRelease(data []byte) (ReleaseRoot, error) {
	var root ReleaseRoot
	document, err := decodeUniqueJSON(data)
	if err != nil {
		return root, fmt.Errorf("release-manifest: %w", err)
	}
	if err = validateSchema("release-manifest", document); err != nil {
		return root, err
	}
	if err = json.Unmarshal(data, &root); err != nil {
		return root, err
	}
	if err = validateRelease(root); err != nil {
		return root, err
	}
	return root, nil
}

func CanonicalRelease(root ReleaseRoot) ([]byte, error) {
	// Validate the typed numbers before JCS can round them to IEEE-754.
	raw, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	if _, err := ParseRelease(raw); err != nil {
		return nil, err
	}
	return canonical.JSON(root)
}

// JSON Schema validates the resulting object. Reject ambiguous JSON object
// keys before building that object, including duplicates in nested objects.
func decodeUniqueJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := readJSONValue(decoder, 0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("unexpected trailing JSON value")
	}
	return value, nil
}

func readJSONValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, fmt.Errorf("JSON nesting exceeds 64 levels")
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := map[string]any{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("invalid JSON property name")
			}
			if _, exists := object[name]; exists {
				return nil, fmt.Errorf("duplicate JSON property %q", name)
			}
			object[name], err = readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		_, err = decoder.Token()
		return object, err
	case json.Delim('['):
		values := []any{}
		for decoder.More() {
			value, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		_, err = decoder.Token()
		return values, err
	default:
		return token, nil
	}
}

var packageID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
var githubSegment = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func repositoryName(raw string) string {
	return strings.TrimPrefix(strings.TrimPrefix(raw, "github:"), "https://github.com/")
}

func validateRepository(raw string) error {
	path := repositoryName(raw)
	owner, repo, ok := strings.Cut(path, "/")
	if !ok || owner == "" || !githubSegment.MatchString(repo) || repo == "." || repo == ".." {
		return fmt.Errorf("invalid GitHub repository %q", raw)
	}
	return nil
}

func validatePackagePath(path string) error {
	for _, part := range strings.Split(path, "/") {
		if !githubSegment.MatchString(part) || part == "." || part == ".." {
			return fmt.Errorf("invalid package selector path %q", path)
		}
	}
	return nil
}

func ValidateExactVersion(raw string) error {
	if _, err := semver.StrictNewVersion(raw); err != nil {
		return fmt.Errorf("expected exact SemVer, got %q", raw)
	}
	return nil
}

// ValidatePackageID checks the form of a package ID.
func ValidatePackageID(id string) error {
	if !packageID.MatchString(id) {
		return fmt.Errorf("invalid package ID %q", id)
	}
	return nil
}

var shortName = regexp.MustCompile(`~[0-9]`)

// ValidateRelativePath accepts a relative path portable across target filesystems.
func ValidateRelativePath(name string) error {
	if !utf8.ValidString(name) || !norm.NFC.IsNormalString(name) || name == "." ||
		!fs.ValidPath(name) || strings.ContainsAny(name, "\\:*?\"<>|") ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fmt.Errorf("unsafe path %q", name)
	}
	for component := range strings.SplitSeq(name, "/") {
		// Windows can open MTPM~1 as .mtpm, so a short name is another spelling of
		// some other path.
		if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") || shortName.MatchString(component) {
			return fmt.Errorf("unsafe path %q", name)
		}
		base, _, _ := strings.Cut(strings.ToUpper(component), ".")
		base = strings.TrimRight(base, " ")
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return fmt.Errorf("reserved path %q", name)
		}
		if len([]rune(base)) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
			strings.ContainsRune("123456789¹²³", []rune(base)[3]) {
			return fmt.Errorf("reserved path %q", name)
		}
	}
	return nil
}

func validateAsset(asset string) error {
	if strings.ContainsAny(asset, "/#?%") || ValidateRelativePath(asset) != nil {
		return fmt.Errorf("invalid asset name %q", asset)
	}
	return nil
}

// ValidateReleaseTag checks that a release tag is a valid Git ref name.
func ValidateReleaseTag(tag string) error {
	if tag == "@" || strings.HasPrefix(tag, "-") || strings.Contains(tag, "..") || strings.Contains(tag, "@{") || strings.ContainsAny(tag, " ~^:?*[\\\x7f") || strings.IndexFunc(tag, func(r rune) bool { return r < 32 }) >= 0 || strings.HasSuffix(tag, ".") {
		return fmt.Errorf("invalid release tag %q", tag)
	}
	for _, part := range strings.Split(tag, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return fmt.Errorf("invalid release tag %q", tag)
		}
	}
	return nil
}

func validateTarget(target Target) error {
	if target.GameBuild != "" {
		if _, err := ParseBuild(target.GameBuild); err != nil {
			return fmt.Errorf("target.game_build: %w", err)
		}
	}
	if target.ModLoaderVersion != "" {
		if err := ValidateExactVersion(target.ModLoaderVersion); err != nil {
			return fmt.Errorf("target.mod_loader_version: %w", err)
		}
	}
	if target.LoaderVersion != "" {
		if err := ValidateExactVersion(target.LoaderVersion); err != nil {
			return fmt.Errorf("target.loader_version: %w", err)
		}
	}
	return nil
}
