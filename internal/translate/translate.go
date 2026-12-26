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

var failed = errors.New("通信または応答のエラー")
var ErrLimited = errors.New("利用制限に達しました。ChatGPT の設定で使用状況を確認してください")
var ErrUnavailable = errors.New("利用できるモデルがありません")

type Client struct {
	token func(context.Context) (string, error)
	http  *http.Client
	Model string
}

func New(token func(context.Context) (string, error), client *http.Client, model string) Client {
	return Client{token, client, model}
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
		return nil, failed
	}
	if res.StatusCode == 200 {
		return res.Body, nil
	}
	res.Body.Close()
	switch res.StatusCode {
	case 401, 403:
		return nil, auth.ErrLogin
	case 429:
		return nil, ErrLimited
	}
	return nil, failed
}

func (r Client) Models(ctx context.Context, token string) ([]Model, error) {
	body, err := r.request(ctx, token, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var result struct{ Models []Model }
	if json.NewDecoder(body).Decode(&result) != nil {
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

func (r Client) Translate(ctx context.Context, input string) (string, error) {
	token, err := r.token(ctx)
	if err != nil {
		return "", err
	}
	if r.Model == "" {
		list, err := r.Models(ctx, token)
		if err != nil {
			return "", err
		}
		r.Model = list[0].Slug
	}
	data, err := json.Marshal(map[string]any{"model": r.Model, "store": false, "stream": true, "instructions": prompt, "input": []map[string]string{{"role": "user", "content": input}}})
	if err != nil {
		return "", failed
	}
	body, err := r.request(ctx, token, "/responses", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer body.Close()
	result, err := completion(body)
	if strings.Contains(result, token) {
		return "", failed
	}
	return result, err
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
	return "", failed
}
