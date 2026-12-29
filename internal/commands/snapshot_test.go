package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

type snapshotSource struct {
	ReleaseSource
	commit        string
	calls         int
	artifactID    string
	changedDigest bool
}

func (s *snapshotSource) Resolve(ctx context.Context, source resolver.SourceSelector, target manifest.Target) (*github.Resolved, error) {
	if source.Selector != s.commit {
		return nil, fmt.Errorf("lost commit selector: %s", source.Selector)
	}
	s.calls++
	source.Selector = "1.0.0"
	r, err := s.ReleaseSource.Resolve(ctx, source, target)
	if err == nil {
		r.Root.Tag = "ci-" + s.commit
		r.Root.Commit = s.commit
		if s.changedDigest {
			r.RootSHA256 = strings.Repeat("b", 64)
		}
		id := s.artifactID
		if id == "" {
			id = "42"
		}
		r.ArchiveURL = fixtureRepo + "/actions/artifacts/" + id
	}
	return r, err
}
func (s *snapshotSource) ResolveTag(ctx context.Context, source resolver.SourceSelector, tag string) (*github.Resolved, error) {
	if tag != "ci-"+s.commit {
		return nil, fmt.Errorf("lost pinned commit: %s", tag)
	}
	source.Selector = s.commit
	return s.Resolve(ctx, source, manifest.Target{})
}
func (s *snapshotSource) ResolveLocked(ctx context.Context, source resolver.SourceSelector, pin manifest.LockedPackage) (*github.Resolved, error) {
	return s.ResolveTag(ctx, source, pin.Release)
}
func TestAddCommitRetainsSelectorWhenLockRemoved(t *testing.T) {
	svc, _, project := newFixture(t)
	snap := &snapshotSource{ReleaseSource: svc.Source, commit: strings.Repeat("a", 40)}
	svc.Source = snap
	if err := svc.Add(t.Context(), project, resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: snap.commit}, Overrides{}); err != nil {
		t.Fatal(err)
	}
	desired := string(mustRead(t, project))
	if !strings.Contains(desired, snap.commit) {
		t.Fatal("desired file lost commit selector")
	}
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(project), "server.lock")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	if snap.calls != 3 {
		t.Fatalf("expected re-resolve by commit, got %d calls", snap.calls)
	}
	snap.artifactID = "43"
	if err := svc.Install(t.Context(), project, true); err != nil {
		t.Fatal(err)
	}
	snap.changedDigest = true
	forgetVerification(t, project)
	if err := svc.Install(t.Context(), project, true); err == nil || !strings.Contains(err.Error(), "differs from lock") {
		t.Fatalf("changed signed digest must fail: %v", err)
	}

}
