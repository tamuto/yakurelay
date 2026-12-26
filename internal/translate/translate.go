package translate

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/tamuto/YakuRelay/internal/auth"
)

//go:embed prompt.txt
var prompt string

const api = "https://api.openai.com/v1"

var incomplete = errors.New("incomplete response")
var network = errors.New("network error")
var failed = errors.New("通信または応答のエラー")
var ErrLimited = errors.New("利用制限に達しました。ChatGPT の設定で使用状況を確認してください")
var ErrUnavailable = errors.New("利用できるモデルがありません")

type Client struct {
	token    func(context.Context) (string, error)
	http     *http.Client
	Model    string
	CacheDir string
}

func New(token func(context.Context) (string, error), client *http.Client, model string) Client {
	return Client{token: token, http: client, Model: model}
}

type Model struct {
	Slug, Visibility string
	Name             string `json:"display_name"`
}

func (r Client) request(ctx context.Context, token, path string, body io.Reader) (io.ReadCloser, error) {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, api+path, body)
	if err != nil {
		return nil, failed
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
	}
	res, err := r.http.Do(req)
	if err != nil {
		if IsTimeout(err) {
			return nil, context.DeadlineExceeded
		}
		return nil, network
	}
	if res.StatusCode == 200 {
		return res.Body, nil
	}
	res.Body.Close()
	switch res.StatusCode {
	case 401:
		return nil, auth.ErrLogin
	case 429:
		return nil, ErrLimited
	}
	return nil, httpStatus(res.StatusCode)
}

func (r Client) Models(ctx context.Context, token string) ([]Model, error) {
	body, err := r.request(ctx, token, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var result struct{ Models []Model }
	if err := json.NewDecoder(body).Decode(&result); err != nil {
		if IsTimeout(err) {
			return nil, context.DeadlineExceeded
		}
		return nil, failed
	}
	var list []Model
	for _, m := range result.Models {
		if m.Visibility == "list" && m.Slug != "" {
			list = append(list, m)
		}
	}
	if len(list) == 0 {
		return nil, ErrUnavailable
	}
	return list, nil
}

const luna = "gpt-6-luna"

// SelectedModel uses the filtered catalog without changing its display order.
func (r Client) SelectedModel(list []Model) string {
	if r.Model != "" {
		return r.Model
	}
	for _, m := range list {
		if m.Slug == luna {
			return luna
		}
	}
	if len(list) == 0 {
		return ""
	}
	return list[0].Slug
}

func (r Client) Translate(ctx context.Context, input string) (string, error) {
	token, err := r.token(ctx)
	if err != nil {
		return "", stageError{"認証", err}
	}
	automatic := r.Model == ""
	if automatic {
		model, err := r.autoModel(ctx, token)
		if err != nil {
			return "", stageError{"モデル一覧の取得", err}
		}
		r.Model = model
	}
	payload := map[string]any{
		"model": r.Model, "store": false, "stream": true,
		"instructions": prompt,
		"input":        []map[string]string{{"role": "user", "content": input}},
	}
	if r.Model == luna {
		payload["reasoning"] = map[string]string{"effort": "none"}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", failed
	}
	body, err := r.request(ctx, token, "/responses", bytes.NewReader(data))
	if err != nil {
		if automatic && (err == httpStatus(400) || err == httpStatus(403) || err == httpStatus(404)) {
			r.clearModel()
		}
		return "", stageError{"翻訳リクエスト", err}
	}
	defer body.Close()
	result, err := completion(body)
	if err != nil || strings.Contains(result, token) {
		if IsTimeout(err) {
			return "", stageError{"訳文の受信", context.DeadlineExceeded}
		}
		return "", stageError{"訳文の受信", incomplete}
	}
	return result, nil
}

type event struct {
	Type, Delta string
	Response    struct {
		Status string
		Output []struct {
			Type    string
			Content []struct{ Type, Text string }
		}
	}
}

// Never publish a partial translation, even if the stream ends cleanly.
func completion(body io.Reader) (string, error) {
	s := bufio.NewScanner(body)
	s.Buffer(nil, 32<<20)
	var deltas strings.Builder
	for s.Scan() {
		line, ok := strings.CutPrefix(s.Text(), "data:")
		if !ok {
			continue
		}
		var e event
		if json.Unmarshal([]byte(line), &e) != nil {
			return "", failed
		}
		switch e.Type {
		case "response.output_text.delta":
			deltas.WriteString(e.Delta)
		case "response.failed", "response.incomplete", "error":
			return "", failed
		case "response.completed":
			if e.Response.Status != "" && e.Response.Status != "completed" {
				return "", failed
			}
			var out strings.Builder
			for _, item := range e.Response.Output {
				if item.Type == "message" {
					for _, part := range item.Content {
						if part.Type != "output_text" {
							return "", failed
						}
						out.WriteString(part.Text)
					}
				}
			}
			if e.Response.Output == nil {
				out.WriteString(deltas.String())
			}
			if strings.TrimSpace(out.String()) == "" {
				return "", failed
			}
			return out.String(), nil
		}
	}
	if IsTimeout(s.Err()) {
		return "", context.DeadlineExceeded
	}
	return "", failed
}
