package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/tamuto/YakuRelay/internal/testutil"
)

func newAccount(t *testing.T) Account {
	return Account{filepath.Join(t.TempDir(), "private"), &http.Client{Transport: testutil.Transport(func(*http.Request) (*http.Response, error) { return nil, failed })}}
}

func seed(t *testing.T, a Account, expires time.Time) {
	err := a.update(t.Context(), func(c *credentials) error {
		*c = credentials{Host: "host", Client: "client", Subject: "subject", Scope: plan, Refresh: "secret", Access: "access", Expires: expires}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRefresh(t *testing.T) {
	a := newAccount(t)
	seed(t, a, time.Now())
	var calls atomic.Int32
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.FormValue("refresh_token") != "secret" || req.FormValue("client_id") != "client" || req.FormValue("resource") != api || req.Form.Has("scope") {
			t.Error("refresh form")
		}
		time.Sleep(10 * time.Millisecond)
		return testutil.Response(200, `{"access_token":"new","refresh_token":"rotated","expires_in":3600}`)
	})
	done := make(chan bool)
	for range 10 {
		go func() { v, err := a.Token(t.Context()); done <- v == "new" && err == nil }()
	}
	for range 10 {
		if !<-done {
			t.Error("token")
		}
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	info, err := os.Stat(filepath.Join(a.dir, "auth.json"))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("mode")
	}
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.FormValue("token") != "rotated" {
			t.Fatal("rotation")
		}
		return testutil.Response(500, "secret")
	})
	if a.Logout(t.Context()) == nil {
		t.Fatal("revocation failure")
	}
	if _, err := a.Token(t.Context()); err != ErrLogin {
		t.Fatal("local logout")
	}
}

func TestLogin(t *testing.T) {
	a := newAccount(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	exchanged := false
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		exchanged = true
		if req.FormValue("client_id") != "issued" || req.FormValue("code_verifier") == "" || req.FormValue("code") != "secret" {
			t.Fatal("exchange")
		}
		return testutil.Response(200, `{"id_token":"invalid","access_token":"secret","expires_in":3600,"scope":"chatgpt.tokens.use.direct"}`)
	})
	err := a.Login(ctx, LoginOptions{Show: func(target, callback string) error {
		client := http.Client{}
		u, err := url.Parse(target)
		if err != nil || u.Scheme != "https" || u.Host != "auth.openai.com" || u.Query().Get("redirect_uri") != callback {
			t.Fatal("target")
		}
		q := u.Query()
		if q.Get("agent_name_hint") != "YakuRelay" || q.Get("client_id") != dynamic || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("ext_agent_host_id") == "" {
			t.Fatal("authorize")
		}
		for _, state := range []string{"wrong", q.Get("state")} {
			res, err := client.Get(q.Get("redirect_uri") + "?client_id=issued&code=secret&state=" + url.QueryEscape(state))
			if err != nil {
				return err
			}
			res.Body.Close()
			if state == "wrong" && res.StatusCode != 400 {
				t.Fatal("state")
			}
		}
		return nil
	}})
	if err != ErrLogin || !exchanged {
		t.Fatal("invalid ID token")
	}
}

func TestProcessRefresh(t *testing.T) {
	const key = "YAKURELAY_TEST_CHILD_DIR"
	if dir := os.Getenv(key); dir != "" {
		a := Account{dir, &http.Client{Transport: testutil.Transport(func(req *http.Request) (*http.Response, error) {
			f, err := os.OpenFile(filepath.Join(dir, "refreshed"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, err
			}
			f.Close()
			time.Sleep(100 * time.Millisecond)
			return testutil.Response(200, `{"access_token":"new","refresh_token":"rotated","expires_in":3600}`)
		})}}
		if token, err := a.Token(t.Context()); err != nil || token != "new" {
			t.Fatal("child refresh")
		}
		return
	}
	a := newAccount(t)
	seed(t, a, time.Now())
	var children []*exec.Cmd
	for range 4 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProcessRefresh$")
		cmd.Env = append(os.Environ(), key+"="+a.dir)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		children = append(children, cmd)
	}
	for _, cmd := range children {
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}
}

func signedIdentity(t *testing.T, nonce string) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks, _ := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256"}}})
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, new(jose.SignerOptions).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	claims, _ := json.Marshal(map[string]any{"iss": issuer, "sub": "user", "aud": "issued", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix()})
	signed, err := signer.Sign(claims)
	if err != nil {
		t.Fatal(err)
	}
	id, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return id, string(jwks)
}

func TestVerifyIdentity(t *testing.T) {
	id, jwks := signedIdentity(t, "nonce")
	a := newAccount(t)
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/.well-known/jwks.json" {
			return testutil.Response(200, jwks)
		}
		return testutil.Response(200, `{"id_token":"`+id+`","access_token":"secret","refresh_token":"refresh","expires_in":3600,"scope":"chatgpt.tokens.use.direct"}`)
	})
	c := credentials{Client: "issued"}
	if err := a.grant(t.Context(), &c, url.Values{}, "wrong"); err == nil {
		t.Fatal("nonce mismatch")
	}
	if err := a.grant(t.Context(), &c, url.Values{}, "nonce"); err != nil || c.Subject != "user" || !c.allowed() {
		t.Fatal("identity", err)
	}
	c.Subject = "another"
	if err := a.grant(t.Context(), &c, url.Values{}, "nonce"); err == nil {
		t.Fatal("identity changed")
	}
}

func TestLoginPaste(t *testing.T) {
	a := newAccount(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	busy, err := listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	var callback, state string
	var attempts, exchanges int
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		exchanges++
		if req.FormValue("code") != "secret" || req.FormValue("redirect_uri") != callback {
			t.Fatal("callback exchange")
		}
		return testutil.Response(400, `{"error":"invalid_grant"}`)
	})
	err = a.Login(ctx, LoginOptions{Port: port, Show: func(target, redirect string) error {
		u, err := url.Parse(target)
		if err != nil || strings.Contains(redirect, busy.Addr().String()) || u.Query().Get("redirect_uri") != redirect {
			t.Fatal("fallback port")
		}
		callback, state = redirect, u.Query().Get("state")
		return nil
	}, Paste: func(retry bool) (string, error) {
		if retry != (attempts > 0) {
			return "", failed
		}
		attempts++
		suffix := "?client_id=issued&code=secret&state=" + state
		switch attempts {
		case 1:
			return "invalid", nil
		case 2:
			return callback + suffix + "wrong", nil
		case 3:
			return "https://example.org/" + suffix, nil
		case 4:
			return callback + suffix, nil
		}
		return "", failed
	}})
	if err != ErrLogin || attempts != 4 || exchanges != 1 {
		t.Fatal("paste validation", err)
	}
}

func TestReauthorizationURL(t *testing.T) {
	c := credentials{Client: "issued", Host: "host", ID: "privateID", Access: "privateAccess", Refresh: "privateRefresh"}
	target := authorize(c, "http://127.0.0.1:1455/auth/callback", "state", "nonce", "verifier")
	u, err := url.Parse(target)
	if err != nil || u.Query().Get("client_id") != "issued" || u.Query().Has("agent_name_hint") || u.Query().Has("id_token_hint") || strings.Contains(target, "private") {
		t.Fatal("unsafe reauthorization URL")
	}
}

func TestReauthorizeWithoutHint(t *testing.T) {
	a := newAccount(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := a.update(ctx, func(c *credentials) error {
		*c = credentials{Client: "issued", Subject: "user", Host: "host", ID: "previous", Access: "old", Scope: plan}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var jwks, id, redirect string
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/.well-known/jwks.json" {
			return testutil.Response(200, jwks)
		}
		if req.FormValue("client_id") != "issued" || req.FormValue("redirect_uri") != redirect || req.FormValue("code") != "test-code" {
			t.Fatal("incorrect reauthorization exchange")
		}
		return testutil.Response(200, `{"id_token":"`+id+`","access_token":"new","refresh_token":"rotated","expires_in":3600,"scope":"chatgpt.tokens.use.direct"}`)
	})
	err := a.Login(ctx, LoginOptions{Show: func(target, callback string) error {
		u, err := url.Parse(target)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Has("id_token_hint") || q.Get("client_id") != "issued" || q.Get("ext_agent_host_id") != "host" || q.Get("nonce") == "" {
			t.Fatal("unexpected reauthorization URL")
		}
		redirect = callback
		id, jwks = signedIdentity(t, q.Get("nonce"))
		// A returning callback may omit client_id.
		req, err := http.NewRequestWithContext(ctx, "GET", callback+"?code=test-code&state="+url.QueryEscape(q.Get("state")), nil)
		if err != nil {
			return err
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatal("callback rejected")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if access, err := a.Token(ctx); err != nil || access != "new" {
		t.Fatal("new credentials not persisted")
	}
}
