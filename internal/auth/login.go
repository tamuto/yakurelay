package auth

import (
	"context"
	"crypto/rand"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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
	}
	// The URL is displayed in the terminal. Never include id_token_hint here.
	return issuer + "/api/accounts/authorize?" + q.Encode()
}

type LoginOptions struct {
	Port  int
	Show  func(target, callback string) error
	Paste func(retry bool) (string, error)
}

func listen(port int) (net.Listener, error) {
	if port < 0 || port > 65535 {
		return nil, failed
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil && port != 0 {
		return net.Listen("tcp4", "127.0.0.1:0")
	}
	return ln, err
}

func callbackValues(raw, callback, state string) (url.Values, bool) {
	base, query, ok := strings.Cut(strings.TrimSpace(raw), "?")
	if !ok || base != callback || strings.Contains(query, "#") {
		return nil, false
	}
	q, err := url.ParseQuery(query)
	if err != nil || len(q["state"]) != 1 || q.Get("state") != state {
		return nil, false
	}
	if !q.Has("error") && (len(q["code"]) != 1 || q.Get("code") == "") {
		return nil, false
	}
	return q, true
}

func (a Account) Login(ctx context.Context, opts LoginOptions) error {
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
	ln, err := listen(opts.Port)
	if err != nil {
		return failed
	}
	defer ln.Close()
	base := "http://" + ln.Addr().String()
	callback := base + "/auth/callback"
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	result := make(chan url.Values, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != ln.Addr().String() || r.Method != "GET" {
			w.WriteHeader(400)
			return
		}
		q, ok := callbackValues(base+r.URL.RequestURI(), callback, state)
		if !ok {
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
	if opts.Show(authorize(before, callback, state, nonce, verifier), callback) != nil {
		return failed
	}
	if opts.Paste != nil {
		go func() {
			for retry := false; ctx.Err() == nil; retry = true {
				raw, err := opts.Paste(retry)
				if err != nil {
					select {
					case result <- nil:
					case <-ctx.Done():
					}
					return
				}
				if q, ok := callbackValues(raw, callback, state); ok {
					select {
					case result <- q:
					case <-ctx.Done():
					}
					return
				}
			}
		}()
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
