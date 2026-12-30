package modsui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/client"
)

func TestOptions(t *testing.T) {
	for name, options := range map[string]Options{
		"no token":             {},
		"home on another host": {Token: token, HomeURL: "//evil.example/"},
		"home with a scheme":   {Token: token, HomeURL: "https://evil.example/"},
		"home with a token":    {Token: token, HomeURL: "/#x"},
		"language":             {Token: token, Language: "de"},
		"theme":                {Token: token, Theme: map[string]string{"--mods-acent": "red"}},
		"theme name":           {Token: token, Theme: map[string]string{"color": "red"}},
		"repository":           {Token: token, Repositories: []Repository{{Repo: "https://example.com/a/b"}}},
	} {
		options.Dir = t.TempDir()
		if _, err := New(options); err == nil {
			t.Error(name, "accepted")
		}
	}
	service, err := New(Options{Dir: t.TempDir(), Token: token, HomeURL: "/?launcher", Theme: map[string]string{"--mods-accent": "red"}, Repositories: []Repository{{Repo: "https://github.com/Author/Mods"}}})
	if err != nil {
		t.Fatal(err)
	}
	if repo := service.list.Repositories[0]; repo.Repo != author || repo.Name != author || service.options.App == "" {
		t.Fatalf("%+v", repo)
	}
}

// TestPage loads everything that the page names, mounted below another path.
func TestPage(t *testing.T) {
	e := setup(t)
	mux := http.NewServeMux()
	mux.Handle("/mods/", http.StripPrefix("/mods", e.handler))
	get := func(path string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Fatal(path, w.Code)
		}
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe") {
			t.Fatal(path, csp)
		}
		if strings.Contains(w.Body.String(), token) {
			t.Fatal(path, "reveals the token")
		}
		return w.Body.String()
	}
	index := get("/mods/", 200)
	for _, file := range []string{"app.js", "app.css"} {
		if !strings.Contains(index, `"./`+file+`"`) {
			t.Error("the page does not load", file)
		}
		get("/mods/"+file, 200)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(get("/mods/config.json", 200)), &config); err != nil || config["app"] != "Garage" || config["home"] != "" {
		t.Fatal(config, err)
	}
	get("/mods/api/mods", 403)
	get("/mods/missing", 404)
	r := httptest.NewRequest("GET", "/mods/api/mods", nil)
	r.Header.Set(TokenHeader, token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestServe(t *testing.T) {
	if err := Serve(t.Context(), "0.0.0.0:0", Options{Dir: t.TempDir()}, func(string) { t.Error("ready") }); err == nil {
		t.Fatal("served to the network")
	}
	ctx, stop := context.WithCancel(t.Context())
	addresses, done := make(chan string, 1), make(chan error, 1)
	go func() {
		done <- Serve(ctx, "127.0.0.1:0", Options{Dir: t.TempDir()}, func(url string) { addresses <- url })
	}()
	address, err := url.Parse(<-addresses)
	if err != nil || len(address.Fragment) < 32 {
		t.Fatal(address, err)
	}
	for name, tc := range map[string]struct {
		change func(*http.Request)
		want   int
	}{
		"own page":     {func(r *http.Request) { r.Header.Set("Origin", "http://"+address.Host) }, 204},
		"localhost":    {func(r *http.Request) { r.Host = "localhost:" + address.Port() }, 204},
		"foreign host": {func(r *http.Request) { r.Host = "evil.example:" + address.Port() }, 421},
		"other port":   {func(r *http.Request) { r.Host = "127.0.0.1:1" }, 421},
		"other page":   {func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, 403},
		"other site":   {func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		"no token":     {func(r *http.Request) { r.Header.Del(TokenHeader) }, 403},
	} {
		r, _ := http.NewRequest("POST", "http://"+address.Host+"/api/mods/notice", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(TokenHeader, address.Fragment)
		tc.change(r)
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(name, err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != tc.want {
			t.Errorf("%s: %d, want %d", name, response.StatusCode, tc.want)
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestClose(t *testing.T) {
	e := setup(t)
	e.add()
	e.service.Close() // nothing runs
	e.atDownload = make(chan struct{})
	op := e.start(actionInstall, lights)
	e.wait(op, func(o operationView) bool { return o.Step == stepDownload })
	e.service.Close()
	e.finish(op, opCancelled)

	close(e.atDownload)
	e.atInstall = make(chan struct{})
	op = e.start(actionInstall, lights)
	e.wait(op, func(o operationView) bool { return o.Step == stepInstall })
	closed := make(chan struct{})
	go func() { e.service.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("closed while files were being written")
	case <-time.After(50 * time.Millisecond):
	}
	close(e.atInstall)
	<-closed
	if mod, ok := e.status.Mod(lights); !ok || mod.State != client.FilesOK {
		t.Fatalf("%+v", mod)
	}
}

func TestSteamLibraries(t *testing.T) {
	root, second := t.TempDir(), t.TempDir()
	escape := func(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }
	vdf := `"libraryfolders" { "0" { "path"		"` + escape(root) + `" } "1" { "path"		"` + escape(second) + `" } "2" { "path" "relative" } "3" { "path" "\\\\server\\share" } }`
	game := func(library string) string { return filepath.Join(library, "steamapps", "common", "Motor Town") }
	want := []string{game(root), game(second)}
	if got := steamGames(root, []byte(vdf)); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got := steamGames(root, nil); !slices.Equal(got, want[:1]) {
		t.Fatal(got)
	}
}

func TestFindGame(t *testing.T) {
	empty, one, two := t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{one, two} {
		program := filepath.Join(dir, "MotorTown", "Binaries", "Win64", "MotorTown-Win64-Shipping.exe")
		if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(program, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if dir, err := FindGame([]string{empty, two}); dir != two || err != nil {
		t.Fatal(dir, err)
	}
	for _, folders := range [][]string{nil, {empty}, {one, two}} {
		if dir, err := FindGame(folders); err == nil {
			t.Errorf("%v: found %s", folders, dir)
		}
	}
}
