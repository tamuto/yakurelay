package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Markdown covers formatted code. Bare commands and snippets need a heuristic.
var command = regexp.MustCompile(`^(?:[$#>] |(?:go|git|npm|pnpm|yarn|cargo|pip|curl|sudo|docker|kubectl|make|cd|ls|cat|echo|export|python3?|yakurelay) |(?:https?://|\.?\.?/)[^ ]+$|[A-Za-z_][\w.]*\s*(?:[:]?=|\(.*\);?$)|(?:func|package|import|const|var|let|def|class|return) )`)

func prose(input string) bool {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" || (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(input)) {
		return false
	}
	src := []byte(input)
	root := goldmark.DefaultParser().Parse(text.NewReader(src))
	found := false
	ast.Walk(root, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindCodeSpan, ast.KindCodeBlock, ast.KindFencedCodeBlock, ast.KindAutoLink:
			return ast.WalkSkipChildren, nil
		}
		if t, ok := n.(*ast.Text); ok {
			line := strings.TrimSpace(string(t.Segment.Value(src)))
			if strings.IndexFunc(line, unicode.IsLetter) >= 0 && !command.MatchString(line) {
				found = true
				return ast.WalkStop, nil
			}
		}
		return ast.WalkContinue, nil
	})
	return found
}

type translator func(context.Context, string) (string, error)

func hook(ctx context.Context, in io.Reader, out io.Writer, tr translator, metrics string) {
	var input struct {
		Event   string `json:"hook_event_name"`
		Message string `json:"last_assistant_message"`
	}
	result := map[string]string{}
	var elapsed time.Duration
	outcome := "skip"
	defer func() {
		json.NewEncoder(out).Encode(result)
		if info, err := os.Lstat(metrics); metrics != "" && err == nil && info.IsDir() {
			f, err := os.OpenFile(filepath.Join(metrics, "metrics.tsv"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if err == nil {
				fmt.Fprintf(f, "%s\t%d\n", outcome, elapsed.Milliseconds())
				f.Close()
			}
		}
	}()
	data, err := io.ReadAll(in)
	if err != nil || json.Unmarshal(data, &input) != nil || input.Event != "Stop" || !prose(input.Message) {
		return
	}
	start := time.Now()
	translated, err := tr(ctx, input.Message)
	elapsed = time.Since(start)
	outcome = "failed"
	if err != nil || ctx.Err() != nil || strings.TrimSpace(translated) == "" || translated == input.Message {
		return
	}
	outcome = "ok"
	result["systemMessage"] = translated
}
