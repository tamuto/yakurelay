package auth

import (
	"context"
	"crypto/rand"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

func authorize(c credentials, redirect, state, nonce, verifier string) string {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {c.Client},
		"ext_agent_host_id":     {c.Host},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"nonce":                 {nonce},
		"resource":              {api},
		"scope":                 {"openid profile email offline_access resource.invoke " + plan},
		"code_challenge_method": {"S256"},
		"code_challenge":        {oauth2.S256ChallengeFromVerifier(verifier)},
	}
	if c.Client == "" {
		q.Set("client_id", dynamic)
		q.Set("agent_name_hint", "YakuRelay")
	} else if c.ID != "" {
		q.Set("id_token_hint", c.ID)
	}
	return issuer + "/api/accounts/authorize?" + q.Encode()
}

func browser(target string) error {
	cmd := exec.Command("xdg-open", target)
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target)
	}
	if err := cmd.Start(); err != nil {
		return failed
	}
	go cmd.Wait()
	return nil
}

func (a Account) login(ctx context.Context, open func(string) error) error {
	var before credentials
	err := a.update(ctx, func(c *credentials) error {
		if c.Host == "" {
			c.Host = uuid.New().URN()
		}
		before = *c
		return nil
	})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return failed
	}
	defer ln.Close()
	base := "http://" + ln.Addr().String()
	callback := base + "/auth/callback"
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	result := make(chan url.Values, 1)
	start := "/" + rand.Text()
	// Keep the ID token hint out of the browser launch command.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != ln.Addr().String() || r.Method != "GET" {
			w.WriteHeader(400)
			return
		}
		if r.URL.Path == start {
			w.Header().Set("Location", authorize(before, callback, state, nonce, verifier))
			w.WriteHeader(302)
			return
		}
		q := r.URL.Query()
		if r.URL.Path != "/auth/callback" || len(q["state"]) != 1 || q.Get("state") != state {
			w.WriteHeader(400)
			return
		}
		io.WriteString(w, "Return to YakuRelay to check the sign-in result.")
		select {
		case result <- q:
		default:
		}
	})
	srv := http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	defer srv.Close()
	go srv.Serve(ln)
	if open(base+start) != nil {
		return failed
	}
	select {
	case <-ctx.Done():
		return failed
	case q := <-result:
		c := before
		if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" || len(q["client_id"]) > 1 {
			return failed
		}
		if c.Client == "" {
			c.Client = q.Get("client_id")
		}
		if c.Client == "" || c.Client == dynamic || q.Has("client_id") && q.Get("client_id") != c.Client {
			return failed
		}
		c.clear()
		err = a.grant(ctx, &c, url.Values{"grant_type": {"authorization_code"},
			"code":          {q.Get("code")},
			"redirect_uri":  {callback},
			"code_verifier": {verifier}}, nonce)
		if err != nil {
			return err
		}
		if !c.allowed() {
			return ErrLogin
		}
		return a.update(ctx, func(saved *credentials) error {
			if *saved != before {
				return failed
			}
			*saved = c
			return nil
		})
	}
}

func (a Account) Login(ctx context.Context) error { return a.login(ctx, browser) }
