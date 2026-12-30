package manifest

import (
	"slices"
	"strings"
)

type Project struct {
	Schema       string                `toml:"schema"`
	Project      ProjectInfo           `toml:"project"`
	Source       Source                `toml:"source,omitempty"`
	Target       Target                `toml:"target"`
	Install      InstallPolicy         `toml:"install,omitempty"`
	Runtime      RuntimePolicy         `toml:"runtime,omitempty"`
	Security     SecurityPolicy        `toml:"security,omitempty"`
	Dependencies map[string]Dependency `toml:"dependencies,omitempty"`
	Secrets      map[string]string     `toml:"secrets,omitempty"`
}
type ProjectInfo struct {
	Name string `toml:"name"`
}
type Source struct {
	Type       string `toml:"type"`
	Repository string `toml:"repository"`
}
type Target struct {
	ModLoaderVersion string `toml:"mod_loader_version,omitempty"`
	Type             string `toml:"type,omitempty"`
	Game             string `toml:"game"`
	GameBuild        string `toml:"game_build,omitempty"`
	Loader           string `toml:"loader,omitempty"`
	LoaderVersion    string `toml:"loader_version,omitempty"`
	Platform         string `toml:"platform,omitempty"`
	Root             string `toml:"root,omitempty"`
	// ClientEXESHA256 is measured from the installed game client. It is not a setting.
	ClientEXESHA256 string `toml:"-"`
}
type RuntimePolicy struct {
	HotReload bool `toml:"hot_reload,omitempty"`
}
type InstallPolicy struct {
	StrictCompatibility bool   `toml:"strict_compatibility,omitempty"`
	RestartPolicy       string `toml:"restart_policy,omitempty"`
}
type SecurityPolicy struct {
	RequireIndependent  bool     `toml:"require_independent,omitempty"`
	AcknowledgeFindings []string `toml:"acknowledge_findings,omitempty"`
	// AllowUnscanned lists the SHA-256 of packages accepted without a scan.
	AllowUnscanned []string `toml:"allow_unscanned,omitempty"`
	// AllowUnknownBuild lists packages accepted for a client EXE that they were
	// not tested with, as "<package SHA-256>:<EXE SHA-256>".
	AllowUnknownBuild []string `toml:"allow_unknown_build,omitempty"`
}
type Dependency struct {
	// Dev is an author's working copy, instead of a release: the folder of its
	// recipe, or the recipe. Build is the folder with the finished files, next to
	// the recipe. Nothing attests such a mod.
	Dev         string          `toml:"dev,omitempty"`
	Build       string          `toml:"build,omitempty"`
	Commit      string          `toml:"commit,omitempty"`
	Version     string          `toml:"version,omitempty"`
	Asset       string          `toml:"asset,omitempty"`
	Source      string          `toml:"source,omitempty"`
	PackagePath string          `toml:"package_path,omitempty"`
	Features    map[string]bool `toml:"features,omitempty"`
	Config      map[string]any  `toml:"config,omitempty"`
	Security    SecurityPolicy  `toml:"security,omitempty"`
	// KeepReplaced names standalone mods the operator runs on purpose although
	// the package replaces them.
	KeepReplaced []string `toml:"keep_replaced,omitempty"`
}
type LockedRuntime struct {
	VendorVersion string `toml:"vendor_version"`
	VendorSHA256  string `toml:"vendor_sha256"`
	Version       string `toml:"version"`
	Protocol      int    `toml:"protocol"`
	HotReload     bool   `toml:"hot_reload"`
	SHA256        string `toml:"sha256"`
	// FilesSHA256 is the digest of what the runtime owns in the target.
	FilesSHA256 string `toml:"files_sha256,omitempty"`
}
type Lock struct {
	LockfileVersion int    `toml:"lockfile_version"`
	Project         string `toml:"project"`
	// Dev names the mods that were installed from a working copy. The lock says
	// nothing else about them, and --locked refuses it.
	Dev      []string        `toml:"dev,omitempty"`
	Target   Target          `toml:"target"`
	Packages []LockedPackage `toml:"package,omitempty"`
	Runtime  *LockedRuntime  `toml:"runtime,omitempty"`
}
type LockedPackage struct {
	ID                    string `toml:"id"`
	Version               string `toml:"version"`
	Source                string `toml:"source"`
	PackagePath           string `toml:"package_path,omitempty"`
	Release               string `toml:"release"`
	Asset                 string `toml:"asset"`
	URL                   string `toml:"url"`
	ReleaseManifestSHA256 string `toml:"release_manifest_sha256"`
	PackageManifestSHA256 string `toml:"package_manifest_sha256"`
	SHA256                string `toml:"sha256"`
	Size                  int64  `toml:"size"`
	// SourceRepositoryID is GitHub's number of the repository in Source. The
	// signer is the release workflow that attested the release, with its tag and
	// commit.
	SourceRepositoryID          string          `toml:"source_repository_id"`
	SignerWorkflow              string          `toml:"signer_workflow"`
	SignerDigest                string          `toml:"signer_digest"`
	Features                    []string        `toml:"features,omitempty"`
	FeatureValues               map[string]bool `toml:"feature_values,omitempty"`
	ConfigSHA256                string          `toml:"config_sha256,omitempty"`
	Config                      map[string]any  `toml:"config,omitempty"`
	DependsOn                   []string        `toml:"depends_on,omitempty"`
	CompatibilityStatus         string          `toml:"compatibility_status"`
	CompatibilityReason         string          `toml:"compatibility_reason"`
	CompatibilityContractSHA256 string          `toml:"compatibility_contract_sha256"`
	AcknowledgedFindings        []string        `toml:"acknowledged_findings,omitempty"`
	// Scan is the result the package was locked with: clean, flagged or none.
	// A lock from an mtpm that did not require a scan leaves it out.
	Scan string `toml:"scan,omitempty"`
	// FilesSHA256 is the digest of what the package owns in the target, and
	// Replaces the standalone mods refused next to it. A locked install checks
	// the target against them without the release.
	FilesSHA256  string   `toml:"files_sha256,omitempty"`
	Replaces     []string `toml:"replaces,omitempty"`
	KeepReplaced []string `toml:"keep_replaced,omitempty"`
	// RuntimeMod means that the shared Lua host starts the package.
	RuntimeMod bool `toml:"runtime_mod,omitempty"`
	// ClientEXESHA256 is the game client the package was installed for.
	ClientEXESHA256 string `toml:"client_exe_sha256,omitempty"`
}
type PackageManifest struct {
	Schema                       string             `toml:"schema"`
	ID                           string             `toml:"id"`
	Version                      string             `toml:"version"`
	License                      string             `toml:"license,omitempty"`
	Replaces                     []string           `toml:"replaces,omitempty"`
	Engine                       Engine             `toml:"engine"`
	TestedBuilds                 []string           `toml:"tested_builds,omitempty"`
	CompatibilityContractVersion int                `toml:"compatibility_contract_version,omitempty"`
	Compatibility                []BuildRange       `toml:"compatibility,omitempty"`
	KnownIncompatible            []BuildRange       `toml:"known_incompatible,omitempty"`
	Dependencies                 map[string]string  `toml:"dependencies,omitempty"`
	DependencySources            map[string]string  `toml:"dependency_sources,omitempty"`
	Features                     map[string]Feature `toml:"features,omitempty"`
	Config                       PackageConfig      `toml:"config,omitempty"`
	ManagedPaths                 []ManagedPath      `toml:"managed_paths,omitempty"`
	// Targets is left out by a package for the dedicated server only.
	Targets          []string `toml:"targets,omitempty"`
	TestedClientEXEs []string `toml:"tested_client_exes,omitempty"`
}

// NeverStarts reports a mod in the Lua host's folder that the host skips,
// because it names no mod_loader range.
func (p PackageManifest) NeverStarts() bool {
	return p.Engine.ModLoader == "" && slices.ContainsFunc(p.ManagedPaths, func(m ManagedPath) bool {
		return strings.HasPrefix(strings.ToLower(m.Target), "mtmod/mods/")
	})
}

type Engine struct {
	ModLoader     string   `toml:"mod_loader,omitempty"`
	Game          string   `toml:"game"`
	Loader        string   `toml:"loader,omitempty"`
	LoaderVersion string   `toml:"loader_version,omitempty"`
	Platforms     []string `toml:"platforms,omitempty"`
}
type BuildRange struct {
	Game     string `toml:"game,omitempty"`
	MinBuild string `toml:"min_build"`
	MaxBuild string `toml:"max_build"`
	Status   string `toml:"status,omitempty"`
	Warning  string `toml:"warning,omitempty"`
	Reason   string `toml:"reason,omitempty"`
}
type Feature struct {
	ConflictsWith    []string `toml:"conflicts_with,omitempty"`
	Type             string   `toml:"type"`
	Default          bool     `toml:"default"`
	RequiresRestart  bool     `toml:"requires_restart,omitempty"`
	RequiresFeatures []string `toml:"requires_features,omitempty"`
}
type PackageConfig struct {
	Migrations   []ConfigMigration `toml:"migrations,omitempty"`
	Schema       string            `toml:"schema,omitempty"`
	SchemaSHA256 string            `toml:"schema_sha256,omitempty"`
	Defaults     string            `toml:"defaults,omitempty"`
	Render       []ConfigRender    `toml:"render,omitempty"`
}
type ConfigMigration struct {
	Rename map[string]string `toml:"rename"`
}

type ConfigRender struct {
	Path    string            `toml:"path"`
	Format  string            `toml:"format"`
	Section string            `toml:"section,omitempty"`
	Keys    map[string]string `toml:"keys,omitempty"`
}
type ManagedPath struct {
	Source   string   `toml:"source"`
	Target   string   `toml:"target"`
	Strategy string   `toml:"strategy"`
	Exclude  []string `toml:"exclude,omitempty"`
	Keys     []string `toml:"keys,omitempty"`
	Lines    []string `toml:"lines,omitempty"`
}
type ReleaseRoot struct {
	Schema     int               `json:"schema"`
	Release    string            `json:"release"`
	Repository string            `json:"repository"`
	Tag        string            `json:"tag"`
	Commit     string            `json:"commit"`
	Artifacts  []ReleaseArtifact `json:"artifacts"`
	Security   *ReleaseSecurity  `json:"security,omitempty"`
}
type ReleaseArtifact struct {
	PackageID             string        `json:"packageId"`
	PackagePath           string        `json:"packagePath,omitempty"`
	Version               string        `json:"version"`
	Asset                 string        `json:"asset"`
	ArchiveSHA256         string        `json:"archiveSha256"`
	ArchiveSize           int64         `json:"size"`
	ManifestPath          string        `json:"manifestPath"`
	PackageManifestSHA256 string        `json:"packageManifestSha256"`
	PackageManifestSize   int64         `json:"packageManifestSize"`
	ConfigSchema          *ReleaseAsset `json:"configSchema,omitempty"`
}
type ReleaseAsset struct {
	Asset  string `json:"asset"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type ReleaseSecurity struct {
	SBOM             *ReleaseAsset     `json:"sbom,omitempty"`
	Provenance       *ReleaseAsset     `json:"provenance,omitempty"`
	ScanAttestations []ScanAttestation `json:"scanAttestations,omitempty"`
	Findings         []ReleaseFinding  `json:"findings,omitempty"`
}
type ScanAttestation struct {
	Provider        string   `json:"provider"`
	Mode            string   `json:"mode"`
	ReportAsset     string   `json:"reportAsset"`
	ReportSHA256    string   `json:"reportSha256"`
	ReportSize      int64    `json:"reportSize"`
	CoversArtifacts []string `json:"coversArtifacts"`
}
type ReleaseFinding struct {
	ID                string             `json:"id"`
	Provider          string             `json:"provider"`
	Artifact          string             `json:"artifact"`
	ArtifactSHA256    string             `json:"artifactSha256"`
	DetectorID        string             `json:"detectorId,omitempty"`
	Engine            string             `json:"engine"`
	EngineVersion     string             `json:"engineVersion,omitempty"`
	Category          string             `json:"category"`
	Label             string             `json:"label"`
	ReportID          string             `json:"reportId,omitempty"`
	ObservedAt        string             `json:"observedAt"`
	AuthorDisposition *AuthorDisposition `json:"authorDisposition,omitempty"`
}
type AuthorDisposition struct {
	Status     string   `json:"status"`
	Claim      string   `json:"claim"`
	Rationale  string   `json:"rationale"`
	Evidence   []string `json:"evidence"`
	ReviewedAt string   `json:"reviewedAt"`
}
