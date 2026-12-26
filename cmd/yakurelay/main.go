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

var version = "v0.2.0"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) < 2 || len(os.Args) > 2 && os.Args[1] != "login" {
		fmt.Fprintln(os.Stderr, "yakurelay login [--paste] [--port N] [--timeout 秒] | status | logout | translate | hook")
		os.Exit(1)
	}
	home, err := os.UserHomeDir()
	dir := ""
	if err == nil {
		dir = filepath.Join(home, ".config", "yakurelay")
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a := app{auth.New(dir, client), dir, client}
	if run(os.Args[1], a, os.Stdin, os.Stdout, os.Stderr, os.Args[2:]...) != 0 {
		os.Exit(1)
	}
}

type session interface {
	Token(context.Context) (string, error)
	Login(context.Context, auth.LoginOptions) error
	Logout(context.Context) error
}

type app struct {
	session
	dir  string
	http *http.Client
}

func run(cmd string, a app, in io.Reader, out, diag io.Writer, args ...string) int {
	timeout := 30 * time.Second
	switch cmd {
	case "login":
		return login(a.session, in, out, diag, args)
	case "hook", "translate":
		timeout = time.Minute
	case "logout":
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := *a.http
	client.Timeout = timeout
	r := translate.New(a.Token, &client, strings.TrimSpace(os.Getenv("YAKURELAY_MODEL")))
	r.CacheDir = a.dir
	var err error
	switch cmd {
	case "hook":
		metrics := ""
		if os.Getenv("YAKURELAY_METRICS") == "1" && filepath.IsAbs(a.dir) {
			metrics = a.dir
		}
		hook.Run(ctx, in, out, r.Translate, metrics)
		return 0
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
				selected := r.SelectedModel(list)
				fmt.Fprintf(out, "選択モデル %q\n", selected)
				found := false
				for _, m := range list {
					fmt.Fprintf(out, "%q  %q\n", m.Slug, m.Name)
					found = found || m.Slug == selected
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
		fmt.Fprintln(diag, "yakurelay login [--paste] [--port N] [--timeout 秒] | status | logout | translate | hook")
		return 1
	}
	if err != nil {
		switch {
		case ctx.Err() != nil:
			fmt.Fprintln(diag, "タイムアウトしました")
		default:
			fmt.Fprintln(diag, translate.Diagnostic(err))
		}
		return 1
	}
	return 0
}
