package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func stop(s string) string {
	data, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "last_assistant_message": s, "cwd": "private", "transcript_path": "private", "prompt": "private", "background_tasks": []string{"private"}})
	return string(data)
}

func TestStop(t *testing.T) {
	source := strings.Repeat("Hello world.\n", 1000)
	translation := strings.Repeat("訳文\n", 4000) + "末尾"
	calls := 0
	var out bytes.Buffer
	Run(t.Context(), strings.NewReader(stop(source)), &out, func(ctx context.Context, s string) (string, error) {
		calls++
		if s != source {
			t.Fatal("unexpected input")
		}
		return translation, nil
	}, "")
	var got map[string]string
	if json.Unmarshal(out.Bytes(), &got) != nil || len(got) != 1 || got["systemMessage"] != translation || calls != 1 {
		t.Fatal("hook output")
	}
}

func TestSkip(t *testing.T) {
	for _, s := range []string{"", "    echo hi", "`code`"} {
		Run(t.Context(), strings.NewReader(stop(s)), io.Discard, func(context.Context, string) (string, error) { t.Fatal(s); return "", nil }, "")
	}
	for _, event := range []string{"SubagentStop", "StopFailure", "Interrupt", ""} {
		Run(t.Context(), strings.NewReader(strings.Replace(stop("Hello"), "Stop", event, 1)), io.Discard, func(context.Context, string) (string, error) { t.Fatal(event); return "", nil }, "")
	}
}

func TestDeadline(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	Run(ctx, strings.NewReader(stop("Hello")), &out, func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "late", nil
	}, dir)
	data, err := os.ReadFile(filepath.Join(dir, "metrics.tsv"))
	if err != nil || !strings.HasPrefix(string(data), "timeout\t") {
		t.Fatal("timeout metrics")
	}
	if !strings.Contains(out.String(), "タイムアウト") || strings.Contains(out.String(), "late") {
		t.Fatal("late response")
	}
}
