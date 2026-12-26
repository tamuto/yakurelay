package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/tamuto/YakuRelay/internal/auth"
	"golang.org/x/term"
)

func login(a session, in io.Reader, out, diag io.Writer, args []string) int {
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Arguments may contain a mistakenly pasted callback.
	paste := flags.Bool("paste", false, "")
	port := flags.Int("port", 1455, "")
	seconds := flags.Int("timeout", 300, "")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *port < 0 || *port > 65535 || *seconds <= 0 || int64(*seconds) > int64((1<<63-1)/time.Second) {
		fmt.Fprintln(diag, "yakurelay login [--paste] [--port N] [--timeout 秒]")
		return 1
	}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, time.Duration(*seconds)*time.Second)
	defer cancel()
	opts := auth.LoginOptions{Port: *port, Show: func(target, callback string) error {
		_, err := fmt.Fprintf(diag, "次の URL をブラウザで開き、ChatGPT プランの利用を許可してください。\n%s\n待ち受け先 %s\n", target, callback)
		return err
	}}
	if *paste {
		file, ok := in.(*os.File)
		if !ok || !term.IsTerminal(int(file.Fd())) {
			fmt.Fprintln(diag, "--paste は入力を非表示にできる端末で実行してください。")
			return 1
		}
		fd := int(file.Fd())
		state, err := term.GetState(fd)
		if err != nil {
			return 1
		}
		// A loopback callback or timeout can finish before ReadPassword returns.
		defer term.Restore(fd, state)
		opts.Paste = func(retry bool) (string, error) {
			if retry {
				fmt.Fprintln(diag, "このログインのコールバック URL を確認してください。")
			}
			fmt.Fprint(diag, "認可後のアドレスバーの URL を貼り付けてください（入力は非表示） ")
			b, err := term.ReadPassword(fd)
			fmt.Fprintln(diag)
			return string(b), err
		}
	}
	if err := a.Login(ctx, opts); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			fmt.Fprintln(diag, "タイムアウトしました")
		} else {
			fmt.Fprintln(diag, "ログインできませんでした。認可と接続を確認してください。")
		}
		return 1
	}
	fmt.Fprintln(out, "ログインしました。yakurelay status でモデルを確認できます。")
	return 0
}
