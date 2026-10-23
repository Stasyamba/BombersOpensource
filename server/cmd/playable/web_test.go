package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithWebRoutingAndFileBoundary(t *testing.T) {
	directory := t.TempDir()
	webDirectory := filepath.Join(directory, "web")
	if err := os.Mkdir(webDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"web/index.html": "<h1>Game</h1>",
		"web/client.js":  "window.game=true;",
		"private.env":    "outside-root-secret",
	} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../private.env", filepath.Join(webDirectory, "leak")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(webDirectory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	handler := withWeb(api, root.FS())
	for _, test := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/", 200},
		{"GET", "/client.js", 200},
		{"POST", "/client.js", 405},
		{"POST", "/api/login", 418},
		{"GET", "/c/tab/ws", 418},
		{"GET", "/ws", 418},
		{"GET", "/healthz", 418},
		{"GET", "/internal/telemetry/metrics", 418},
		{"POST", "/internal/bots/admit", 418},
		{"POST", "/internal/bots/complete", 418},
		{"GET", "/internal/unknown", 418},
		{"GET", "/../private.env", 404},
		{"GET", "/leak", 404},
	} {
		t.Run(test.method+test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
			if recorder.Code != test.status {
				t.Fatalf("status=%d, want %d; body=%s", recorder.Code, test.status, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), "outside-root-secret") {
				t.Fatal("served a file outside the web root")
			}
		})
	}
}

func TestWithWebInternalAPIBypassesStaticFiles(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "index.html"), []byte("<h1>Game SPA</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(directory, "internal"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "internal", "bots"), []byte("static bot asset"), 0600); err != nil {
		t.Fatal(err)
	}
	api := http.NewServeMux()
	for _, path := range []string{"/internal/bots/admit", "/internal/bots/complete"} {
		api.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer service-token" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		})
	}
	handler := withWeb(api, os.DirFS(directory))
	for _, tc := range []struct {
		method, path, token string
		want                int
	}{
		{http.MethodPost, "/internal/bots/admit", "", http.StatusForbidden},
		{http.MethodPost, "/internal/bots/admit", "Bearer service-token", http.StatusAccepted},
		{http.MethodPost, "/internal/bots/complete", "", http.StatusForbidden},
		{http.MethodPost, "/internal/bots/complete", "Bearer service-token", http.StatusAccepted},
		{http.MethodGet, "/internal/bots", "", http.StatusNotFound},
		{http.MethodGet, "/internal/missing", "", http.StatusNotFound},
	} {
		t.Run(tc.method+tc.path+tc.token, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.token != "" {
				request.Header.Set("Authorization", tc.token)
			}
			handler.ServeHTTP(recorder, request)
			if recorder.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", recorder.Code, tc.want, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), "Game SPA") || strings.Contains(recorder.Body.String(), "static bot asset") {
				t.Fatalf("internal API served static content: %s", recorder.Body.String())
			}
		})
	}
}
