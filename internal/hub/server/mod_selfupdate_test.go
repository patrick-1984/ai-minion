package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/selfupdate"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/version"
)

func TestDockerUpdateSkipsCarriedImage(t *testing.T) {
	dir, err := os.MkdirTemp("", "minion-docker-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	const tag = "v0.35.1"
	digest := "sha256:" + strings.Repeat("a", 64)
	docker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/_ping":
			_, _ = io.WriteString(w, "OK")
		case strings.HasPrefix(r.URL.Path, "/containers/") && r.Method == http.MethodGet:
			_, _ = fmt.Fprintf(w, `{"Id":"running","Image":"sha256:local","Config":{"Image":%q,"Env":[%q]},"Mounts":[{"Type":"bind","Destination":%q}]}`, selfupdate.Repository+":latest", "MINION_DATA_DIR="+dir, dir)
		case strings.HasPrefix(r.URL.Path, "/images/") && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"Id":"sha256:local"}`)
		default:
			t.Errorf("unexpected Docker request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	})}
	go func() { _ = docker.Serve(listener) }()
	t.Cleanup(func() { _ = docker.Close() })

	old := version.Version
	version.Version = "v0.35.0"
	t.Cleanup(func() { version.Version = old })
	var man version.Manifest
	u := &selfUpdater{docker: selfupdate.NewDocker(socket), socket: socket, checker: &updates.Checker{},
		setting: func(key string) (string, error) {
			if key == config.KeySelfUpdate {
				return "auto", nil
			}
			return config.UpdateChannelLatest, nil
		},
		verified: func(context.Context, version.Selector) (version.Release, version.Manifest, error) {
			return version.Release{Tag: tag}, man, nil
		},
		online: func() []workers.Online { return nil },
	}
	for _, tt := range []struct{ name, components string }{
		{"signed build", `"components":{"hub-image":"v0.35.0"},`},
		{"digest without components", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			man, err = version.ParseManifest([]byte(fmt.Sprintf(`{"schema":1,"version":%q,"protocol_range":{"min":"1.0","max":"1.1"},"artifacts":[],%s"image":{"repository":%q,"digest":%q}}`, tag, tt.components, selfupdate.Repository, digest)), tag)
			if err != nil {
				t.Fatal(err)
			}
			got, err := u.update(context.Background(), false)
			if err != nil || got.Started || got.Reason != "already up to date (build v0.35.0, carried into v0.35.1)" {
				t.Fatalf("carried Hub: %+v, %v", got, err)
			}
		})
	}
}

func TestOnlyABrowserSessionActingAsItselfReplacesTheHub(t *testing.T) {
	session := &api.Call{}
	session.Principal = authz.Principal{Kind: authz.KindBrowserSession, UserID: "admin"}
	if !mayReplaceHub(session) {
		t.Error("an administrator's browser session was refused")
	}
	actAs := &api.Call{}
	actAs.Principal = authz.NewActAsPrincipal("admin", "u2", time.Now().Add(time.Hour))
	actAs.Identity.ActingAs = "u2"
	key := &api.Call{}
	key.Principal = authz.Principal{Kind: authz.KindAPIKey, UserID: "admin"}
	worker := &api.Call{}
	worker.Principal = authz.Principal{Kind: authz.KindWorker}
	for name, c := range map[string]*api.Call{"act-as": actAs, "api key": key, "worker": worker} {
		if mayReplaceHub(c) {
			t.Errorf("%s may replace the Hub", name)
		}
	}
}
