package modsui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// TokenHeader carries Options.Token. A browser cannot send it to another origin
// without a preflight, which nothing here answers.
const TokenHeader = "X-Mods-Token"

// Handler serves the page at / and the API below /api/mods. The page finds the
// API next to itself, so mount it wherever you like:
//
//	mux.Handle("/mods/", http.StripPrefix("/mods", service.Handler()))
//
// It checks the token and sets the page's security headers. The server around it
// must listen on a loopback address only and refuse a foreign Host.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(page))
	mux.HandleFunc("/config.json", s.serveConfig)
	mux.Handle("/api/", s.requireToken(s.api()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// The files keep their names when the program is updated.
		h.Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	})
}

// serveConfig answers without the token, so it has nothing private.
func (s *Service) serveConfig(w http.ResponseWriter, _ *http.Request) {
	config := struct {
		App          string            `json:"app"`
		Home         string            `json:"home"`
		Language     string            `json:"language"`
		Theme        map[string]string `json:"theme"`
		Repositories []string          `json:"repositories"`
	}{s.options.App, s.options.HomeURL, s.options.Language, orEmpty(s.options.Theme), []string{}}
	for _, repo := range s.options.Repositories {
		config.Repositories = append(config.Repositories, repo.Repo)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

func (s *Service) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.options.Token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(TokenHeader)), []byte(s.options.Token)) != 1 {
			http.Error(w, "The token is missing or wrong.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// onlyJSON limits a route to JSON bodies of at most maxBody bytes. DELETE needs
// no body: a browser never sends it to another origin without a preflight.
func onlyJSON(maxBody int64, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && (r.Method != http.MethodDelete || r.ContentLength != 0) && r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// NewToken returns a random token.
func NewToken() string {
	var entropy [24]byte
	rand.Read(entropy[:])
	return hex.EncodeToString(entropy[:])
}

// Serve shows the Mods screens on a loopback address, such as "127.0.0.1:0",
// until ctx ends. It is for programs without a server of their own. ready gets
// the address of the page with the token. Without Options.Token it makes one.
func Serve(ctx context.Context, address string, options Options, ready func(url string)) error {
	if options.Token == "" {
		options.Token = NewToken()
	}
	service, err := New(options)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		return fmt.Errorf("%s is not a loopback address", address)
	}
	server := &http.Server{
		Handler:           ownHost(http.NewCrossOriginProtection().Handler(service.Handler())),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	stopped := context.AfterFunc(ctx, func() { server.Close() })
	defer stopped()
	defer service.Close()
	service.Start()
	ready(fmt.Sprintf("http://%s/#%s", listener.Addr(), options.Token))
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ownHost defeats DNS rebinding: the Host must be the address that accepted the
// connection, or localhost.
func ownHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local, _ := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if local == nil || !isOwnHost(r.Host, local) {
			http.Error(w, "Open the address that the program printed.", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isOwnHost(value string, local *net.TCPAddr) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		host, port = strings.Trim(value, "[]"), "80"
	}
	return port == strconv.Itoa(local.Port) && (strings.EqualFold(host, "localhost") || local.IP.Equal(net.ParseIP(host)))
}
