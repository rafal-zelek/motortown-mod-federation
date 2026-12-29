package resolver

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const (
	Latest           = "latest"
	LatestCompatible = "latest-compatible"
)

var (
	ownerPattern        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
	pathPattern         = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	ErrPackageNotFound  = errors.New("package absent from release")
	ErrAmbiguousPackage = errors.New("release has multiple matching packages; specify a package path")
)

type SourceSelector struct {
	RepositoryURL string
	PackagePath   string
	PackageID     string
	Selector      string
}

func ParseSourceURL(raw string) (SourceSelector, error) {
	var source SourceSelector
	if strings.ContainsAny(raw, "%?#") {
		return source, errors.New("source URL cannot contain escapes, queries or fragments")
	}
	repositoryAndPath, version, found := strings.Cut(raw, "@")
	if !found || (version != Latest && version != LatestCompatible && !IsExactVersion(version) && !IsCommit(version)) {
		return source, errors.New("source URL requires an exact SemVer, full 40-character commit SHA, latest or latest-compatible selector")
	}
	// The settings file writes sources as github:owner/repository.
	if short, ok := strings.CutPrefix(repositoryAndPath, "github:"); ok {
		repositoryAndPath = "https://github.com/" + short
	}
	parsed, err := url.Parse(repositoryAndPath)
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, "github.com") || parsed.User != nil {
		return source, errors.New("source must be an HTTPS GitHub repository URL")
	}
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if len(parts) < 2 || !ownerPattern.MatchString(parts[0]) {
		return source, errors.New("source must include a repository owner and name")
	}
	for _, part := range parts[1:] {
		if !pathPattern.MatchString(part) || part == "." || part == ".." {
			return source, errors.New("invalid repository name or package path")
		}
	}
	source.RepositoryURL = "https://github.com/" + strings.ToLower(strings.Join(parts[:2], "/"))
	source.PackagePath = strings.Join(parts[2:], "/")
	source.Selector = version
	return source, nil
}

func IsExactVersion(version string) bool {
	return manifest.ValidateExactVersion(version) == nil
}

func SelectArtifact(root manifest.ReleaseRoot, packagePath string) (manifest.ReleaseArtifact, error) {
	return SelectSourceArtifact(root, SourceSelector{PackagePath: packagePath})
}

func SelectSourceArtifact(root manifest.ReleaseRoot, source SourceSelector) (manifest.ReleaseArtifact, error) {
	artifacts, err := SelectSourceArtifacts(root, source)
	if err != nil {
		return manifest.ReleaseArtifact{}, err
	}
	if len(artifacts) != 1 {
		return manifest.ReleaseArtifact{}, errors.New("release has multiple package versions; specify an exact version")
	}
	return artifacts[0], nil
}

func SelectSourceArtifacts(root manifest.ReleaseRoot, source SourceSelector) ([]manifest.ReleaseArtifact, error) {
	var results []manifest.ReleaseArtifact
	exact := IsExactVersion(source.Selector)

	for _, artifact := range root.Artifacts {
		if exact && artifact.Version != source.Selector {
			continue
		}
		path := artifact.PackagePath
		if path == "" {
			path = artifact.PackageID
		}
		if source.PackagePath != "" && path != source.PackagePath ||
			source.PackageID != "" && artifact.PackageID != source.PackageID {
			continue
		}
		if len(results) != 0 && results[0].PackageID != artifact.PackageID {
			return nil, ErrAmbiguousPackage
		}
		results = append(results, artifact)
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("%w (path %q, ID %q)", ErrPackageNotFound, source.PackagePath, source.PackageID)
	}
	if source.PackagePath == "" && source.PackageID == "" {
		for _, artifact := range root.Artifacts {
			if artifact.PackageID != results[0].PackageID {
				return nil, ErrAmbiguousPackage
			}
		}
	}
	return results, nil
}

// IsCommit accepts only a complete lowercase Git commit object ID.
func IsCommit(value string) bool { return regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(value) }
