package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	err := a.login(ctx, func(target string) error {
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Get(target)
		if err != nil {
			return err
		}
		res.Body.Close()
		u, _ := res.Location()
		q := u.Query()
		if q.Get("agent_name_hint") != "YakuRelay" || q.Get("client_id") != dynamic || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("ext_agent_host_id") == "" {
			t.Fatal("authorize")
		}
		for _, state := range []string{"wrong", q.Get("state")} {
			res, err = client.Get(q.Get("redirect_uri") + "?client_id=issued&code=secret&state=" + url.QueryEscape(state))
			if err != nil {
				return err
			}
			res.Body.Close()
			if state == "wrong" && res.StatusCode != 400 {
				t.Fatal("state")
			}
		}
		return nil
	})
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

func TestVerifyIdentity(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks, _ := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256"}}})
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, new(jose.SignerOptions).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	claims, _ := json.Marshal(map[string]any{"iss": issuer, "sub": "user", "aud": "issued", "nonce": "nonce", "exp": time.Now().Add(time.Hour).Unix()})
	signed, err := signer.Sign(claims)
	if err != nil {
		t.Fatal(err)
	}
	id, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	a := newAccount(t)
	a.http.Transport = testutil.Transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/.well-known/jwks.json" {
			return testutil.Response(200, string(jwks))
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
