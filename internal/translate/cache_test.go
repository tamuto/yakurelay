package translate

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamuto/YakuRelay/internal/testutil"
)

func TestWeeklySelection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "model.json")
	calls := 0
	code := 500
	client := &http.Client{Transport: testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/models" {
			calls++
			return testutil.Response(200, `{"models":[{"slug":"first","visibility":"list"}]}`)
		}
		return testutil.Response(code, "")
	})}
	token := "original"
	run := func(want int) {
		t.Helper()
		r := New(func(context.Context) (string, error) { return token, nil }, client, "")
		r.CacheDir = dir
		_, err := r.Translate(t.Context(), "Hello")
		if err == nil || calls != want {
			t.Fatalf("catalog requests %d, want %d, error %v", calls, want, err)
		}
	}
	run(1)
	data, err := os.ReadFile(path)
	var cached selection
	if err != nil || json.Unmarshal(data, &cached) != nil || time.Until(cached.Expires) < 167*time.Hour || time.Until(cached.Expires) > 168*time.Hour {
		t.Fatal("expected weekly cache")
	}
	token = "refreshed"
	run(1)
	code = 404
	run(1)
	code = 500
	run(2)
	if err := os.WriteFile(path, []byte(`{"Model":"first","Expires":"2000-01-01T00:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	run(3)
}
