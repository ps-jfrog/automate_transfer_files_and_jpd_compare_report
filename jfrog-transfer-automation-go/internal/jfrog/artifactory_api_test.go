package jfrog

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type recorder struct {
	mu   sync.Mutex
	reqs []string
	auth []string
}

func (r *recorder) handler(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.reqs = append(r.reqs, req.Method+" "+req.URL.RequestURI())
		r.auth = append(r.auth, req.Header.Get("Authorization")+"|"+req.Header.Get("Accept"))
		r.mu.Unlock()
		h(w, req)
	})
}

func TestURLForms(t *testing.T) {
	for _, tc := range []struct{ base, want string }{
		{"https://x.example.com", "https://x.example.com/artifactory/api/storageinfo"},
		{"https://x.example.com/", "https://x.example.com/artifactory/api/storageinfo"},
		{"https://x.example.com/artifactory", "https://x.example.com/artifactory/api/storageinfo"},
		{"https://x.example.com/artifactory/", "https://x.example.com/artifactory/api/storageinfo"},
	} {
		c := NewArtifactoryClient(tc.base, "t", true, 5, 0)
		if got := c.apiURL("api/storageinfo"); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.base, got, tc.want)
		}
	}
}

func TestStorageAndHeaders(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/artifactory/api/storageinfo/calculate":
			w.Write([]byte(`{"info":"scheduled"}`))
		case "/artifactory/api/storageinfo":
			w.Write([]byte(`{"storageSummary":{"binariesSize":"12345678901234567890"},"n":12345678901234567}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewArtifactoryClient(srv.URL, "tok", true, 5, 0)
	if err := c.CalculateStorage(0); err != nil {
		t.Fatal(err)
	}
	info, err := c.GetStorageInfo()
	if err != nil {
		t.Fatal(err)
	}
	if info["n"].(interface{ String() string }).String() != "12345678901234567" {
		t.Errorf("number corrupted: %v", info["n"])
	}
	if rec.reqs[0] != "POST /artifactory/api/storageinfo/calculate" || rec.reqs[1] != "GET /artifactory/api/storageinfo" {
		t.Errorf("reqs: %v", rec.reqs)
	}
	if rec.auth[0] != "Bearer tok|application/json" {
		t.Errorf("auth: %v", rec.auth)
	}
}

func TestUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	}))
	defer srv.Close()
	c := NewArtifactoryClient(srv.URL+"/artifactory", "tok", true, 5, 0)
	err := c.CalculateStorage(0)
	var he *HTTPStatusError
	if !errors.As(err, &he) || he.StatusCode != 401 || he.URL != srv.URL+"/artifactory/api/storageinfo/calculate" {
		t.Fatalf("err = %v", err)
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv2.Close()
	_, err = NewArtifactoryClient(srv2.URL, "t", true, 5, 0).GetStorageInfo()
	if !errors.As(err, &he) || he.StatusCode != 503 {
		t.Fatalf("err = %v", err)
	}
}

func TestGetRepositoriesDedup(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("type") {
		case "local":
			w.Write([]byte(`[{"key":"a"},{"key":"b"},{"type":"nokey"}]`))
		case "federated":
			w.Write([]byte(`[{"key":"b"},{"key":"c"}]`))
		}
	}))
	defer srv.Close()
	c := NewArtifactoryClient(srv.URL, "tok", true, 5, 0)
	repos, err := c.GetRepositories([]string{"local", "federated"})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range repos {
		keys = append(keys, r["key"].(string))
	}
	if len(keys) != 3 || keys[0] != "a" || keys[1] != "b" || keys[2] != "c" {
		t.Errorf("keys = %v", keys)
	}
	if rec.reqs[1] != "GET /artifactory/api/repositories?type=federated" {
		t.Errorf("reqs = %v", rec.reqs)
	}
}
