package translate

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Markdown covers formatted code. Bare commands and snippets need a heuristic.
var command = regexp.MustCompile(`^(?:[$#>] |(?:go|git|npm|pnpm|yarn|cargo|pip|curl|sudo|docker|kubectl|make|cd|ls|cat|echo|export|python3?|yakurelay) |(?:https?://|\.?\.?/)[^ ]+$|[A-Za-z_][\w.]*\s*(?:[:]?=|\(.*\);?$)|(?:func|package|import|const|var|let|def|class|return) )`)

func HasProse(input string) bool {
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
