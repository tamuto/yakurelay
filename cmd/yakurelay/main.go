package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tamuto/YakuRelay/internal/auth"
	"github.com/tamuto/YakuRelay/internal/hook"
	"github.com/tamuto/YakuRelay/internal/translate"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "yakurelay login | status | logout | translate | hook")
		os.Exit(1)
	}
	home, err := os.UserHomeDir()
	dir := ""
	if err == nil {
		dir = filepath.Join(home, ".config", "yakurelay")
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a := app{auth.New(dir, client), dir, client}
	if run(os.Args[1], a, os.Stdin, os.Stdout, os.Stderr) != 0 {
		os.Exit(1)
	}
}

type session interface {
	Token(context.Context) (string, error)
	Login(context.Context) error
	Logout(context.Context) error
}

type app struct {
	session
	dir  string
	http *http.Client
}

func run(cmd string, a app, in io.Reader, out, diag io.Writer) int {
	timeout := 30 * time.Second
	switch cmd {
	case "login":
		timeout = 5 * time.Minute
	case "hook":
		timeout = 12 * time.Second
	case "logout":
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r := translate.New(a.Token, a.http, strings.TrimSpace(os.Getenv("YAKURELAY_MODEL")))
	var err error
	switch cmd {
	case "hook":
		metrics := ""
		if os.Getenv("YAKURELAY_METRICS") == "1" && filepath.IsAbs(a.dir) {
			metrics = a.dir
		}
		hook.Run(ctx, in, out, r.Translate, metrics)
		return 0
	case "login":
		fmt.Fprintln(diag, "Sign in with ChatGPT をブラウザで開きます。翻訳には ChatGPT プランを使用します。")
		err = a.Login(ctx)
		if err == nil {
			fmt.Fprintln(out, "ログインしました。yakurelay status でモデルを確認できます。")
		}
	case "logout":
		err = a.Logout(ctx)
		if err == nil {
			fmt.Fprintln(out, "ログアウトしました。")
		}
	case "status":
		var token string
		token, err = a.Token(ctx)
		if err == nil {
			var list []translate.Model
			list, err = r.Models(ctx, token)
			if err == nil {
				fmt.Fprintln(out, "ログイン済み（ChatGPT プランを使用）")
				if r.Model == "" {
					r.Model = list[0].Slug
				}
				fmt.Fprintf(out, "選択モデル %q\n", r.Model)
				found := false
				for _, m := range list {
					fmt.Fprintf(out, "%q  %q\n", m.Slug, m.Name)
					found = found || m.Slug == r.Model
				}
				if !found {
					fmt.Fprintln(diag, "YAKURELAY_MODEL が一覧にありません")
					return 1
				}
			}
		}
	case "translate":
		var input []byte
		input, err = io.ReadAll(in)
		if err == nil && translate.HasProse(string(input)) {
			var result string
			result, err = r.Translate(ctx, string(input))
			if err == nil {
				_, err = fmt.Fprintln(out, result)
			}
		}
	default:
		fmt.Fprintln(diag, "yakurelay login | status | logout | translate | hook")
		return 1
	}
	if err != nil {
		switch {
		case ctx.Err() != nil:
			fmt.Fprintln(diag, "タイムアウトしました")
		case err == auth.ErrLogin || err == translate.ErrLimited || err == translate.ErrUnavailable:
			fmt.Fprintln(diag, err)
		default:
			fmt.Fprintln(diag, "処理に失敗しました。通信、利用制限、モデル設定、保存先を確認してください。")
		}
		return 1
	}
	return 0
}
