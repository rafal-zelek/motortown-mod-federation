package github

import (
	"net/http"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
)

type storedToken string

func (s storedToken) Get(string, string) ([]byte, error) {
	if s == "" {
		return nil, credentials.ErrNotFound
	}
	return []byte(s), nil
}

func TestUnauthorizedNamesTheRejectedToken(t *testing.T) {
	for _, test := range []struct {
		name, env, stored, want string
	}{
		{name: "environment", env: "env-secret", stored: "stored-secret", want: "the token in MOTORTOWN_GITHUB_TOKEN is invalid or expired. Installing a public release needs no token, so you can also unset MOTORTOWN_GITHUB_TOKEN"},
		{name: "store", stored: "stored-secret", want: "the token stored by mtpm auth github is invalid or expired. Installing a public release needs no token, so you can also run mtpm auth github logout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MOTORTOWN_GITHUB_TOKEN", test.env)
			client := &Client{Credentials: storedToken(test.stored), APIBaseURL: "http://127.0.0.1:1",
				HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
				})}}
			s, err := client.session(fixtureRepository)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.get(t.Context(), "/releases", "application/json", false)
			if err == nil || !strings.Contains(err.Error(), "GitHub HTTP status 401: "+test.want) {
				t.Fatalf("got %v", err)
			}
			for _, secret := range []string{"env-secret", "stored-secret", "Actions"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("unexpected %q in %q", secret, err)
				}
			}
		})
	}
}
