package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, s string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(s))}, nil
}

func stop(s string) string {
	data, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "last_assistant_message": s, "cwd": "private", "transcript_path": "private", "prompt": "private", "background_tasks": []string{"private"}})
	return string(data)
}

func TestRelay(t *testing.T) {
	source := "# Test\n- Run `go test ./...` in /tmp/src\nhttps://example.org\n```go\nfunc main() {}\n```\n" + strings.Repeat("A long message.\n", 900)
	translation := strings.Repeat("訳文\n", 4000) + "末尾"
	data, _ := json.Marshal(translation)
	calls := 0
	r := relay{func(context.Context) (string, error) { return "secret", nil }, &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer secret" {
			t.Fatal("authorization")
		}
		if req.URL.String() == api+"/models" {
			return response(200, `{"models":[{"slug":"hidden"},{"slug":"first","visibility":"list"},{"slug":"other","visibility":"list"}]}`)
		}
		calls++
		b, _ := io.ReadAll(req.Body)
		var v map[string]any
		json.Unmarshal(b, &v)
		input, _ := json.Marshal(v["input"])
		want, _ := json.Marshal([]map[string]string{{"role": "user", "content": source}})
		if req.URL.String() != api+"/responses" || len(v) != 5 || v["model"] != "first" || v["store"] != false || v["stream"] != true || v["instructions"] != prompt || !bytes.Equal(input, want) {
			t.Fatal("request")
		}
		return response(200, fmt.Sprintf("data: "+`{"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":%s}]}]}}`+"\n\n", data))
	})}, ""}
	var out bytes.Buffer
	hook(t.Context(), strings.NewReader(stop(source)), &out, r.translate, "")
	var got map[string]string
	if json.Unmarshal(out.Bytes(), &got) != nil || len(got) != 1 || got["systemMessage"] != translation || calls != 1 {
		t.Fatal("hook output")
	}
}

func TestSkip(t *testing.T) {
	for _, s := range []string{"", " \n", "42", "```sh\ngo test\n```", "~~~js\nfoo()\n~~~", "    echo hi", "`x`", "go test ./...", "fmt.Println(123)", "https://example.org"} {
		if prose(s) {
			t.Errorf("not skipped %q", s)
		}
	}
	for _, event := range []string{"SubagentStop", "StopFailure", "Interrupt", ""} {
		hook(t.Context(), strings.NewReader(strings.Replace(stop("Hello"), "Stop", event, 1)), io.Discard, func(context.Context, string) (string, error) { t.Fatal(event); return "", nil }, "")
	}
}

func TestSilentFailure(t *testing.T) {
	t.Setenv("YAKURELAY_MODEL", "chosen")
	t.Setenv("YAKURELAY_METRICS", "1")
	a := newAccount(t)
	for _, code := range []int{0, 429, 401, 500, 200, -1, -2, -3} {
		if code == 429 {
			seed(t, a, time.Now().Add(time.Hour))
		}
		a.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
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
				return response(200, `data: {"type":"response.output_text.delta","delta":"secret"}`)
			}
			if code == 200 {
				return response(200, `data: {"type":"response.completed","response":{"output":[]}}`)
			}
			return response(code, "secret")
		})
		var out, diag bytes.Buffer
		if run("hook", a, strings.NewReader(stop("Hello")), &out, &diag) != 0 || out.String() != "{}\n" || diag.Len() != 0 {
			t.Fatal(code)
		}
		run("translate", a, strings.NewReader("Hello"), &out, &diag)
		if strings.Contains(diag.String()+out.String(), "secret") {
			t.Fatal("leak")
		}
	}
	b, err := os.ReadFile(filepath.Join(a.dir, "metrics.tsv"))
	if err != nil || strings.Count(string(b), "failed\t") != 8 || strings.Contains(string(b), "secret") || strings.Contains(string(b), "Hello") {
		t.Fatal("metrics")
	}
}

func TestCLI(t *testing.T) {
	a := newAccount(t)
	seed(t, a, time.Now().Add(time.Hour))
	t.Setenv("YAKURELAY_MODEL", "chosen")
	a.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/models" {
			return response(200, `{"models":[{"slug":"chosen","display_name":"Test","visibility":"list"}]}`)
		}
		data, _ := io.ReadAll(req.Body)
		if !bytes.Contains(data, []byte(`"model":"chosen"`)) {
			t.Fatal("model")
		}
		return response(200, `data: {"type":"response.output_text.delta","delta":"訳文"}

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

func TestDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	hook(ctx, strings.NewReader(stop("Hello")), &out, func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "late", nil
	}, "")
	if out.String() != "{}\n" {
		t.Fatal("late response")
	}
}
