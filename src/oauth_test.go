package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOAuthCallbackRejectsWrongState(t *testing.T) {
	p := &pendingLogin{state: "fixture-state", result: make(chan callbackResult, 1)}
	m := &loginManager{pending: p}
	w := httptest.NewRecorder()
	m.handleCallback(w, httptest.NewRequest(http.MethodGet, "/auth/callback?state=wrong&code=fixture", nil))
	if w.Code != 400 || len(p.result) != 0 {
		t.Fatal("wrong OAuth state accepted")
	}
	w = httptest.NewRecorder()
	m.handleCallback(w, httptest.NewRequest(http.MethodGet, "/auth/callback?state=fixture-state&code=fixture", nil))
	if w.Code != 200 || len(p.result) != 1 {
		t.Fatal("valid OAuth callback rejected")
	}
}

func TestOAuthExchangeAndCancellation(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"email": "oauth@example.invalid", "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "fixture-account"}})
	idToken := "header." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Error("wrong token method")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("code_verifier") != "fixture-verifier" || r.Form.Get("grant_type") != "authorization_code" {
			t.Error("missing PKCE verifier")
		}
		json.NewEncoder(w).Encode(tokenResponse{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", IDToken: idToken, ExpiresIn: 3600})
	}))
	defer server.Close()
	t.Setenv("CODEX_TOKEN_URL", server.URL)
	store := &accountStore{path: filepath.Join(t.TempDir(), "accounts.json")}
	m := newLoginManager(store)
	p := &pendingLogin{verifier: "fixture-verifier"}
	a, err := m.complete(context.Background(), p, "http://localhost:1455/auth/callback", url.Values{"code": {"fixture-code"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.Email != "oauth@example.invalid" || len(store.list()) != 1 {
		t.Fatal("exchange did not persist actual identity")
	}
	var auth codexAuth
	if err := json.Unmarshal(a.Auth, &auth); err != nil || auth.Tokens.AccountID != "fixture-account" {
		t.Fatal("account id lost")
	}
	before, _ := os.ReadFile(store.path)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = m.complete(ctx, p, "http://localhost:1455/auth/callback", url.Values{"code": {"fixture-code"}}); err == nil {
		t.Fatal("cancelled exchange accepted")
	}
	after, _ := os.ReadFile(store.path)
	if string(before) != string(after) {
		t.Fatal("cancelled exchange modified store")
	}
}

func TestReloginOnlyUpdatesSelectedAccount(t *testing.T) {
	target := reviewAccount("target@example.invalid")
	target.ID = "existing-id"
	target.CodexHome = t.TempDir()
	target.UserDataDir = t.TempDir()
	target.CreatedAt = time.Unix(100, 0)
	other := reviewAccount("other@example.invalid")
	other.ID = "other-id"
	store := &accountStore{path: filepath.Join(t.TempDir(), "accounts.json"), accounts: []Account{target, other}}
	m := newLoginManager(store)
	pending := &pendingLogin{email: target.Email, targetID: target.ID}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		payload, _ := json.Marshal(map[string]string{"email": r.Form.Get("code")})
		json.NewEncoder(w).Encode(tokenResponse{
			AccessToken: "new-access", RefreshToken: "new-refresh",
			IDToken: "header." + base64.RawURLEncoding.EncodeToString(payload) + ".signature",
		})
	}))
	defer server.Close()
	t.Setenv("CODEX_TOKEN_URL", server.URL)
	complete := func(email string) error {
		_, err := m.complete(context.Background(), pending, "http://localhost:1455/auth/callback", url.Values{"code": {email}})
		return err
	}
	if err := complete(other.Email); err == nil {
		t.Fatal("重新登入不可接受其他帳號")
	}
	if _, err := os.Stat(store.path); !os.IsNotExist(err) {
		t.Fatalf("登入帳號不符時不可寫入帳號檔：%v", err)
	}
	if err := complete(target.Email); err != nil {
		t.Fatal(err)
	}
	got := store.list()
	if len(got) != 2 || got[0].ID != target.ID || got[0].AccessToken != "new-access" ||
		got[0].CodexHome != target.CodexHome || got[0].UserDataDir != target.UserDataDir ||
		!got[0].CreatedAt.Equal(target.CreatedAt) || string(got[1].Auth) != string(other.Auth) {
		t.Fatal("重新登入必須保留既有帳號設定，只更新指定帳號的登入資料")
	}

	authPath := filepath.Join(target.CodexHome, "auth.json")
	if err := os.WriteFile(authPath, target.Auth, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_SWITCH_ENV_FILE", filepath.Join(t.TempDir(), "account.env"))
	if _, err := m.useAccount(target.ID, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := accountFromAuth(raw)
	if err != nil || applied.AccessToken != "new-access" {
		t.Fatal("套用時不可用舊登入檔覆蓋重新登入的憑證")
	}
}

func TestExistingBackupStopsTransactionWithoutWrites(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(p, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+".bak", []byte("backup"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceFiles([]fileUpdate{{p, []byte("new")}}); err == nil {
		t.Fatal("existing backup must block commit")
	}
	actual, _ := os.ReadFile(p)
	backup, _ := os.ReadFile(p + ".bak")
	if string(actual) != "old" || string(backup) != "backup" {
		t.Fatal("failed preflight changed data")
	}
}
