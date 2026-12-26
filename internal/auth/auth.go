package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gofrs/flock"
)

const (
	issuer  = "https://auth.openai.com"
	api     = "https://api.openai.com/v1"
	plan    = "chatgpt.tokens.use.direct"
	dynamic = "dynamic_agent_client"
)

var ErrLogin = errors.New("yakurelay login が必要です")
var failed = errors.New("通信または応答のエラー")

type credentials struct {
	Host, Client, Subject      string
	Access, Refresh, ID, Scope string
	Expires                    time.Time
}

func (c credentials) allowed() bool {
	return c.Access != "" && slices.Contains(strings.Fields(c.Scope), plan)
}

func (c *credentials) clear() { *c = credentials{Host: c.Host, Client: c.Client, Subject: c.Subject} }

type Account struct {
	dir  string
	http *http.Client
}

func New(dir string, client *http.Client) Account { return Account{dir, client} }

// A separate lock survives atomic replacement of auth.json.
func (a Account) update(ctx context.Context, fn func(*credentials) error) error {
	if !filepath.IsAbs(a.dir) {
		return failed
	}
	if err := os.MkdirAll(a.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(a.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 && runtime.GOOS != "windows" {
		return failed
	}
	l := flock.New(filepath.Join(a.dir, "auth.lock"))
	ok, err := l.TryLockContext(ctx, 40*time.Millisecond)
	if err != nil || !ok {
		return failed
	}
	defer l.Unlock()
	path := filepath.Join(a.dir, "auth.json")
	var old credentials
	data, err := os.ReadFile(path)
	if err == nil {
		data, err = protect(data, false)
		if err != nil || json.Unmarshal(data, &old) != nil || old.Host == "" {
			return failed
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	c := old
	if err := fn(&c); err != nil {
		return err
	}
	if old == c {
		return nil
	}
	f, err := os.CreateTemp(a.dir, ".auth-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	data, err = json.Marshal(c)
	if err == nil {
		data, err = protect(data, true)
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return failed
	}
	return os.Rename(f.Name(), path)
}

func (a Account) form(ctx context.Context, path string, v url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", issuer+"/api/accounts/oauth/"+path, strings.NewReader(v.Encode()))
	if err != nil {
		return nil, failed
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return a.http.Do(req)
}

func (a Account) grant(ctx context.Context, c *credentials, v url.Values, nonce string) error {
	v.Set("client_id", c.Client)
	v.Set("resource", api)
	res, err := a.form(ctx, "token", v)
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if err != nil {
		return failed
	}
	defer res.Body.Close()
	var t struct {
		Access   string `json:"access_token"`
		Refresh  string `json:"refresh_token"`
		ID       string `json:"id_token"`
		Lifetime int64  `json:"expires_in"`
		Scope    *string
		Error    string
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&t); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return failed
	}
	if res.StatusCode != 200 {
		if t.Error == "invalid_grant" || t.Error == "invalid_client" {
			return ErrLogin
		}
		return failed
	}
	if t.Access == "" || t.Lifetime <= 0 {
		return failed
	}
	if nonce != "" || t.ID != "" {
		ctx = oidc.ClientContext(ctx, a.http)
		keys := oidc.NewRemoteKeySet(ctx, issuer+"/.well-known/jwks.json")
		verifier := oidc.NewVerifier(issuer, keys, &oidc.Config{ClientID: c.Client, SupportedSigningAlgs: []string{"RS256"}})
		id, err := verifier.Verify(ctx, t.ID)
		if err != nil || id.Subject == "" || nonce != "" && id.Nonce != nonce || c.Subject != "" && c.Subject != id.Subject {
			return ErrLogin
		}
		c.Subject = id.Subject
		c.ID = t.ID
	}
	if t.Scope != nil {
		c.Scope = *t.Scope
	}
	if t.Refresh != "" {
		c.Refresh = t.Refresh
	}
	c.Access = t.Access
	c.Expires = time.Now().Add(time.Duration(t.Lifetime) * time.Second)
	return nil
}

func (a Account) Token(ctx context.Context) (string, error) {
	var access string
	err := a.update(ctx, func(c *credentials) error {
		if !c.allowed() {
			return ErrLogin
		}
		if time.Until(c.Expires) < time.Minute {
			if c.Refresh == "" {
				return ErrLogin
			}
			err := a.grant(ctx, c, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.Refresh}}, "")
			if err == ErrLogin {
				c.clear()
				return nil
			}
			if err != nil {
				return err
			}
		}
		if c.allowed() {
			access = c.Access
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if access == "" {
		return "", ErrLogin
	}
	return access, nil
}

func (a Account) Logout(ctx context.Context) error {
	var revokeErr error
	err := a.update(ctx, func(c *credentials) error {
		if c.Refresh != "" {
			res, err := a.form(ctx, "revoke", url.Values{"client_id": {c.Client}, "token": {c.Refresh}, "token_type_hint": {"refresh_token"}})
			if err != nil {
				revokeErr = failed
			} else {
				res.Body.Close()
				if res.StatusCode != 200 {
					revokeErr = failed
				}
			}
		}
		c.clear()
		return nil
	})
	if err != nil {
		return err
	}
	return revokeErr
}
