package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReloadProtocolAndExactAcknowledgement(t *testing.T) {
	for _, test := range []struct {
		name      string
		protocol  int
		id        string
		malformed bool
		want      string
	}{
		{name: "success", protocol: 1, id: "fixture.sampler"},
		{name: "protocol major mismatch", protocol: 2, id: "fixture.sampler", want: "protocol mismatch"},
		{name: "exact id", protocol: 1, id: "fixture.other", want: "exact mod id"},
		{name: "malformed reply", malformed: true, want: "malformed runtime acknowledgement"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			dev := filepath.Join(root, "MotorTown/Binaries/Win64/ue4ss/Mods/MTModHost/Scripts/dev.lua")
			if err := os.MkdirAll(filepath.Dir(dev), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dev, []byte("-- fixture"), 0644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			ready := make(chan error, 1)
			go func() {
				path := filepath.Join(root, "mtmod/control/reload-request.json")
				for {
					data, err := os.ReadFile(path)
					if err != nil {
						select {
						case <-ctx.Done():
							ready <- ctx.Err()
							return
						case <-time.After(5 * time.Millisecond):
							continue
						}
					}
					var request struct {
						Protocol  int
						ID, Token string
						Expires   int64
					}
					if err := json.Unmarshal(data, &request); err != nil {
						ready <- err
						return
					}
					if request.Protocol != 1 || request.ID != "fixture.sampler" {
						ready <- context.Canceled
						return
					}
					reply := []byte("{")
					if !test.malformed {
						reply, _ = json.Marshal(map[string]any{"protocol": test.protocol, "id": test.id, "token": request.Token, "status": "ok", "message": "loaded"})
					}
					ready <- os.WriteFile(filepath.Join(root, "mtmod/control/reload-"+request.Token+".json"), reply, 0600)
					return
				}
			}()
			var out, stderr bytes.Buffer
			err := run(ctx, []string{"reload", "fixture.sampler", "--root", root, "--timeout", "2s"}, &out, &stderr)
			if test.want == "" && err != nil {
				t.Fatal(err)
			}
			if test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("got %v, want %s", err, test.want)
			}
			if err := <-ready; err != nil {
				t.Fatal(err)
			}
		})
	}
}
