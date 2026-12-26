package hook

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tamuto/YakuRelay/internal/translate"
)

type translator func(context.Context, string) (string, error)

func Run(ctx context.Context, in io.Reader, out io.Writer, tr translator, metrics string) {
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
	if err != nil || json.Unmarshal(data, &input) != nil || input.Event != "Stop" || !translate.HasProse(input.Message) {
		return
	}
	start := time.Now()
	translated, err := tr(ctx, input.Message)
	elapsed = time.Since(start)
	outcome = "failed"
	if ctx.Err() == context.DeadlineExceeded || translate.IsTimeout(err) {
		if !translate.IsTimeout(err) {
			err = context.DeadlineExceeded
		}
		outcome = "timeout"
	}
	if err != nil || ctx.Err() != nil {
		result["systemMessage"] = "YakuRelay: " + translate.Diagnostic(err)
		return
	}
	if strings.TrimSpace(translated) == "" {
		result["systemMessage"] = "YakuRelay: 訳文が空です"
		return
	}
	if translated == input.Message {
		return
	}
	outcome = "ok"
	result["systemMessage"] = translated
}
