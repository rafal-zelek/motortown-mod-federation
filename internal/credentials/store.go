// Package credentials never persists a plaintext fallback or exposes secret values in formatting.
package credentials

import (
	"errors"
	"fmt"
	keyring "github.com/zalando/go-keyring"
	"io"
	"os"
	"runtime"
	"strings"
)

type Secret []byte

func (s Secret) MarshalJSON() ([]byte, error) { return []byte(`"[REDACTED]"`), nil }

func (s Secret) String() string                { return "[REDACTED]" }
func (s Secret) GoString() string              { return "[REDACTED]" }
func (s Secret) Format(f fmt.State, verb rune) { fmt.Fprint(f, "[REDACTED]") }

type Source string

const (
	SourceNone        Source = "none"
	SourceEnvironment Source = "environment"
	SourceStore       Source = "platform-store"
	SourceStdin       Source = "stdin"
)
const (
	ServiceVT     = "virustotal"
	ServiceGitHub = "github"
)

var ErrNotFound = errors.New("credential not found")

type Store interface {
	Get(service, account string) ([]byte, error)
	Set(service, account string, secret []byte) error
	Delete(service, account string) error
	Backend() string
}
type PlatformStore struct{}

func (PlatformStore) Get(s, a string) ([]byte, error) {
	v, e := keyring.Get("mtpm/"+s, a)
	if errors.Is(e, keyring.ErrNotFound) {
		return nil, ErrNotFound
	}
	if e != nil {
		return nil, errors.New("platform credential store unavailable")
	}
	return []byte(v), nil
}
func (PlatformStore) Set(s, a string, v []byte) error {
	if len(v) == 0 {
		return errors.New("empty credential")
	}
	if err := keyring.Set("mtpm/"+s, a, string(v)); err != nil {
		return errors.New("platform credential store unavailable; no plaintext fallback")
	}
	return nil
}
func (PlatformStore) Delete(s, a string) error {
	e := keyring.Delete("mtpm/"+s, a)
	if errors.Is(e, keyring.ErrNotFound) {
		return nil
	}
	if e != nil {
		return errors.New("platform credential store unavailable")
	}
	return nil
}
func (PlatformStore) Backend() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS Keychain"
	case "windows":
		return "Windows Credential Manager"
	case "linux":
		return "Secret Service"
	}
	return "unsupported"
}
func envName(s string) string {
	switch s {
	case ServiceVT, "vt":
		return "MOTORTOWN_VT_API_KEY"
	case ServiceGitHub:
		return "MOTORTOWN_GITHUB_TOKEN"
	}
	return ""
}
func ResolveWith(store Store, env func(string) string, service, account string) (Secret, Source, error) {
	if n := envName(service); n != "" {
		if v := env(n); v != "" {
			return Secret(v), SourceEnvironment, nil
		}
	}
	v, e := store.Get(service, account)
	if errors.Is(e, ErrNotFound) {
		return nil, SourceNone, nil
	}
	if e != nil {
		return nil, SourceNone, e
	}
	if len(v) == 0 {
		return nil, SourceNone, nil
	}
	return Secret(v), SourceStore, nil
}
func Resolve(s, a string) (Secret, Source, error) {
	return ResolveWith(PlatformStore{}, os.Getenv, s, a)
}
func Set(s, a string, v []byte) error { return (PlatformStore{}).Set(s, a, v) }
func Delete(s, a string) error        { return (PlatformStore{}).Delete(s, a) }
func ReadStdin(r io.Reader) (Secret, error) {
	b, e := io.ReadAll(io.LimitReader(r, 65537))
	if e != nil {
		return nil, errors.New("read credential from stdin failed")
	}
	if len(b) > 65536 {
		return nil, errors.New("credential too long")
	}
	b = []byte(strings.TrimRight(string(b), "\r\n"))
	if len(b) == 0 {
		return nil, errors.New("empty credential")
	}
	return Secret(b), nil
}

type Status struct {
	Available bool
	Source    Source
	Backend   string
}

func AuthStatus(store Store, env func(string) string, s, a string) (Status, error) {
	v, source, e := ResolveWith(store, env, s, a)
	return Status{len(v) > 0, source, store.Backend()}, e
}
