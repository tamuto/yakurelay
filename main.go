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
	a := account{dir, client}
	if run(os.Args[1], a, os.Stdin, os.Stdout, os.Stderr) != 0 {
		os.Exit(1)
	}
}

func run(cmd string, a account, in io.Reader, out, diag io.Writer) int {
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
	r := relay{a.token, a.http, strings.TrimSpace(os.Getenv("YAKURELAY_MODEL"))}
	var err error
	switch cmd {
	case "hook":
		metrics := ""
		if os.Getenv("YAKURELAY_METRICS") == "1" && filepath.IsAbs(a.dir) {
			metrics = a.dir
		}
		hook(ctx, in, out, r.translate, metrics)
		return 0
	case "login":
		fmt.Fprintln(diag, "Sign in with ChatGPT をブラウザで開きます。翻訳には ChatGPT プランを使用します。")
		err = a.login(ctx, browser)
		if err == nil {
			fmt.Fprintln(out, "ログインしました。yakurelay status でモデルを確認できます。")
		}
	case "logout":
		err = a.logout(ctx)
		if err == nil {
			fmt.Fprintln(out, "ログアウトしました。")
		}
	case "status":
		var token string
		token, err = a.token(ctx)
		if err == nil {
			var list []model
			list, err = r.models(ctx, token)
			if err == nil {
				fmt.Fprintln(out, "ログイン済み（ChatGPT プランを使用）")
				if r.model == "" {
					r.model = list[0].Slug
				}
				fmt.Fprintf(out, "選択モデル %q\n", r.model)
				found := false
				for _, m := range list {
					fmt.Fprintf(out, "%q  %q\n", m.Slug, m.Name)
					found = found || m.Slug == r.model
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
		if err == nil && prose(string(input)) {
			var result string
			result, err = r.translate(ctx, string(input))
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
		case err == needLogin || err == limited || err == unavailable:
			fmt.Fprintln(diag, err)
		default:
			fmt.Fprintln(diag, "処理に失敗しました。通信、利用制限、モデル設定、保存先を確認してください。")
		}
		return 1
	}
	return 0
}
