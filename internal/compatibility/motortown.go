package compatibility

import "github.com/rafal-zelek/motortown-mod-federation/internal/manifest"

type Build = manifest.Build

func ParseBuild(raw string) (Build, error) { return manifest.ParseBuild(raw) }

func Compare(a, b Build) int { return manifest.CompareBuild(a, b) }
