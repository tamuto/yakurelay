package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamuto/YakuRelay/internal/auth"
	"github.com/tamuto/YakuRelay/internal/testutil"
)

func stop(s string) string {
	data, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "last_assistant_message": s, "cwd": "private", "transcript_path": "private", "prompt": "private", "background_tasks": []string{"private"}})
	return string(data)
}

type fakeSession struct{ loggedIn bool }

func (s *fakeSession) Token(context.Context) (string, error) {
	if !s.loggedIn {
		return "", auth.ErrLogin
	}
	return "access", nil
}
func (s *fakeSession) Login(context.Context, auth.LoginOptions) error { s.loggedIn = true; return nil }
func (s *fakeSession) Logout(context.Context) error                   { s.loggedIn = false; return nil }
func TestSafeFailure(t *testing.T) {
	t.Setenv("YAKURELAY_MODEL", "chosen")
	t.Setenv("YAKURELAY_METRICS", "1")
	session := &fakeSession{}
	a := app{session, t.TempDir(), &http.Client{}}
	for _, code := range []int{0, 429, 401, 500, 200, -1, -2, -3} {
		if code == 429 {
			session.loggedIn = true
		}
		a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
			if code == 0 {
				t.Fatal("unexpected request")
			}
			if code == -1 {
				return nil, errors.New("secret")
			}
			if code == -2 {
				return nil, context.DeadlineExceeded
			}
			if code == -3 {
				return testutil.Response(200, `data: {"type":"response.output_text.delta","delta":"secret"}`)
			}
			if code == 200 {
				return testutil.Response(200, `data: {"type":"response.completed","response":{"output":[]}}`)
			}
			return testutil.Response(code, "secret")
		})
		var out, diag bytes.Buffer
		want := map[int]string{0: "login", 429: "利用制限", 401: "login", 500: "HTTP 500", 200: "完全な訳文", -1: "接続", -2: "タイムアウト", -3: "完全な訳文"}
		if run("hook", a, strings.NewReader(stop("Hello")), &out, &diag) != 0 || !strings.Contains(out.String(), want[code]) || diag.Len() != 0 {
			t.Fatal(code)
		}
		run("translate", a, strings.NewReader("Hello"), &out, &diag)
		if strings.Contains(diag.String()+out.String(), "secret") {
			t.Fatal("leak")
		}
	}
	b, err := os.ReadFile(filepath.Join(a.dir, "metrics.tsv"))
	if err != nil || strings.Count(string(b), "failed\t") != 7 || strings.Count(string(b), "timeout\t") != 1 || strings.Contains(string(b), "secret") || strings.Contains(string(b), "Hello") {
		t.Fatal("metrics")
	}
}

func TestCLI(t *testing.T) {
	session := &fakeSession{}
	a := app{session, t.TempDir(), &http.Client{}}
	session.loggedIn = true
	t.Setenv("YAKURELAY_MODEL", "chosen")
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/models" {
			return testutil.Response(200, `{"models":[{"slug":"chosen","display_name":"Test","visibility":"list"}]}`)
		}
		data, _ := io.ReadAll(req.Body)
		if !bytes.Contains(data, []byte(`"model":"chosen"`)) {
			t.Fatal("model")
		}
		return testutil.Response(200, `data: {"type":"response.output_text.delta","delta":"訳文"}

data: {"type":"response.completed","response":{"status":"completed"}}
`)
	})
	var out, diag bytes.Buffer
	if run("status", a, nil, &out, &diag) != 0 || !strings.Contains(out.String(), "chosen") || strings.Contains(out.String(), "secret") || strings.Contains(out.String(), "access") {
		t.Fatal("status")
	}
	out.Reset()
	if run("translate", a, strings.NewReader("Test"), &out, &diag) != 0 || out.String() != "訳文\n" || diag.Len() != 0 {
		t.Fatal("translate")
	}
}

func TestHookTranslation(t *testing.T) {
	t.Setenv("YAKURELAY_MODEL", "chosen")
	calls := 0
	client := &http.Client{Transport: testutil.Transport(func(req *http.Request) (*http.Response, error) {
		calls++
		var body struct{ Input []struct{ Content string } }
		if json.NewDecoder(req.Body).Decode(&body) != nil || len(body.Input) != 1 || body.Input[0].Content != "Hello" {
			t.Fatal("unexpected translation input")
		}
		return testutil.Response(200, `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"こんにちは"}]}]}}`)
	})}
	a := app{&fakeSession{loggedIn: true}, t.TempDir(), client}
	var out, diag bytes.Buffer
	if run("hook", a, strings.NewReader(stop("Hello")), &out, &diag) != 0 || calls != 1 || out.String() != `{"systemMessage":"こんにちは"}`+"\n" || diag.Len() != 0 {
		t.Fatal("hook translation failed")
	}
}

func TestLoginArguments(t *testing.T) {
	for _, args := range [][]string{{"--paste"}, {"--port", "65536"}, {"--timeout", "0"}, {"--paste", "secret"}} {
		var out, diag bytes.Buffer
		a := app{session: &fakeSession{}}
		if run("login", a, strings.NewReader("secret"), &out, &diag, args...) == 0 || out.Len() != 0 || strings.Contains(diag.String(), "secret") {
			t.Fatal("unexpected login or leaked argument")
		}
	}
}

func TestStatusPrefersLuna(t *testing.T) {
	t.Setenv("YAKURELAY_MODEL", "")
	client := &http.Client{Transport: testutil.Transport(func(*http.Request) (*http.Response, error) {
		return testutil.Response(200, `{"models":[{"slug":"first","visibility":"list"},{"slug":"gpt-6-luna","visibility":"list"}]}`)
	})}
	a := app{&fakeSession{loggedIn: true}, t.TempDir(), client}
	var out, diag bytes.Buffer
	if run("status", a, nil, &out, &diag) != 0 || !strings.Contains(out.String(), `選択モデル "gpt-6-luna"`) {
		t.Fatal(out.String(), diag.String())
	}
}

func TestTranslationBudgetAndModelReuse(t *testing.T) {
	t.Setenv("YAKURELAY_MODEL", "")
	catalogs := 0
	a := app{&fakeSession{true}, t.TempDir(), &http.Client{Timeout: 30 * time.Second}}
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) < 55*time.Second {
			t.Fatal("short translation deadline")
		}
		if req.URL.Path == "/v1/models" {
			catalogs++
			return testutil.Response(200, `{"models":[{"slug":"first","visibility":"list"}]}`)
		}
		return testutil.Response(200, "data: "+`{"type":"response.output_text.delta","delta":"訳文"}`+"\ndata: "+`{"type":"response.completed"}`)
	})
	for _, cmd := range []string{"hook", "translate"} {
		input := "Hello"
		if cmd == "hook" {
			input = stop(input)
		}
		var out bytes.Buffer
		if run(cmd, a, strings.NewReader(input), &out, io.Discard) != 0 || !strings.Contains(out.String(), "訳文") {
			t.Fatal(cmd)
		}
	}
	if catalogs != 1 {
		t.Fatalf("catalog requests: %d", catalogs)
	}
}
