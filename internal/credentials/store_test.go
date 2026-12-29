package credentials

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fake struct {
	v     []byte
	e     error
	calls int
}

func (f *fake) Get(s, a string) ([]byte, error) { f.calls++; return f.v, f.e }
func (f *fake) Set(s, a string, v []byte) error { return nil }
func (f *fake) Delete(s, a string) error        { return nil }
func (f *fake) Backend() string                 { return "test" }
func TestResolve(t *testing.T) {
	f := &fake{e: ErrNotFound}
	v, s, e := ResolveWith(f, func(string) string { return "fixture" }, ServiceVT, "default")
	if e != nil || string(v) != "fixture" || s != SourceEnvironment || f.calls != 0 {
		t.Fatal("env did not win")
	}
	v, s, e = ResolveWith(f, func(string) string { return "" }, ServiceVT, "default")
	if e != nil || len(v) != 0 || s != SourceNone {
		t.Fatal("absent credential")
	}
	f.e = errors.New("store unavailable")
	if _, _, e = ResolveWith(f, func(string) string { return "" }, ServiceVT, "default"); e == nil {
		t.Fatal("hidden unavailable store")
	}
}
func TestSecrets(t *testing.T) {
	s := Secret("secret-fixture")
	for _, format := range []string{"%s", "%v", "%+v", "%#v", "%q", "%x"} {
		if strings.Contains(fmt.Sprintf(format, s), "secret-fixture") {
			t.Fatal("secret printed")
		}
	}
	if _, e := ReadStdin(strings.NewReader("\n")); e == nil {
		t.Fatal("empty credential")
	}
	v, e := ReadStdin(strings.NewReader("fixture\n"))
	if e != nil || string(v) != "fixture" {
		t.Fatal("stdin")
	}
}
