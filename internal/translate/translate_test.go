package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tamuto/YakuRelay/internal/testutil"
)

func TestRelay(t *testing.T) {
	source := "# Test\n- Run `go test ./...` in /tmp/src\nhttps://example.org\n```go\nfunc main() {}\n```\n" + strings.Repeat("A long message.\n", 900)
	translation := strings.Repeat("訳文\n", 4000) + "末尾"
	data, _ := json.Marshal(translation)
	calls := 0
	r := Client{func(context.Context) (string, error) { return "secret", nil }, &http.Client{Transport: testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer secret" {
			t.Fatal("authorization")
		}
		if req.URL.String() == api+"/models" {
			return testutil.Response(200, `{"models":[{"slug":"hidden"},{"slug":"first","visibility":"list"},{"slug":"other","visibility":"list"}]}`)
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
		return testutil.Response(200, fmt.Sprintf("data: "+`{"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":%s}]}]}}`+"\n\n", data))
	})}, ""}
	got, err := r.Translate(t.Context(), source)
	if err != nil || got != translation || calls != 1 {
		t.Fatal("translation")
	}
}
func TestSkip(t *testing.T) {
	for _, s := range []string{"", " \n", "42", "```sh\ngo test\n```", "~~~js\nfoo()\n~~~", "    echo hi", "`x`", "go test ./...", "fmt.Println(123)", "https://example.org"} {
		if HasProse(s) {
			t.Errorf("not skipped %q", s)
		}
	}
}
