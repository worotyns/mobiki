package web

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var mcpTokenRe = regexp.MustCompile(`mobiki_mcp_mcp-[a-z0-9]+_[A-Za-z0-9_-]+`)

func TestMCPTokenAPIAuthCSRFAndOneTimePlaintext(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.baseURL = "https://wiki.example.com"
	})
	env.addAuthor("author-aaaaaa", "Alice Author")
	env.addAuthor("author-bbbbbb", "Bob Author")
	aliceSess, aliceCookie := env.sessionFor("author-aaaaaa")
	_, bobCookie := env.sessionFor("author-bbbbbb")

	// Unauthenticated requests are rejected.
	if rec := env.get("/api/mcp/tokens"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/mcp/tokens anonymous = %d, want 401", rec.Code)
	}
	if rec := env.postJSON(nil, aliceCookie, "/api/mcp/tokens", map[string]any{"scopes": []string{"search"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/mcp/tokens without CSRF = %d, want 403", rec.Code)
	}
	anonCSRF, anonCookie := env.anonCSRF()
	rec := env.doRequest(http.MethodPost, "/api/mcp/tokens", []byte(`{"scopes":["search"]}`), "application/json", []*http.Cookie{anonCookie}, map[string]string{
		"X-CSRF-Token": anonCSRF,
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/mcp/tokens anonymous with CSRF = %d, want 401", rec.Code)
	}

	// Invalid token parameters are rejected.
	for _, tc := range []struct {
		name    string
		payload map[string]any
		code    string
	}{
		{"missing scopes", map[string]any{"name": "x"}, "invalid_scopes"},
		{"empty scopes", map[string]any{"name": "x", "scopes": []string{}}, "invalid_scopes"},
		{"bad scope", map[string]any{"scopes": []string{"admin"}}, "invalid_scopes"},
		{"long name", map[string]any{"name": strings.Repeat("x", 61), "scopes": []string{"search"}}, "invalid_token_name"},
		{"bad name chars", map[string]any{"name": "bad\nname", "scopes": []string{"search"}}, "invalid_token_name"},
	} {
		rec := env.postJSON(aliceSess, aliceCookie, "/api/mcp/tokens", tc.payload)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		body := decodeJSONBody(t, rec)
		if body["code"] != tc.code {
			t.Errorf("%s code = %v, want %s", tc.name, body["code"], tc.code)
		}
	}

	// Create token: 201, no-store, one-time plaintext plus config snippet.
	rec = env.postJSON(aliceSess, aliceCookie, "/api/mcp/tokens", map[string]any{
		"name":   "My Client",
		"scopes": []string{"search", "edit"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/mcp/tokens = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	created := decodeJSONBody(t, rec)
	token, _ := created["token"].(string)
	id, _ := created["id"].(string)
	if !mcpTokenRe.MatchString(token) || !strings.HasPrefix(token, "mobiki_mcp_"+id+"_") {
		t.Fatalf("unexpected token %q / id %q", token, id)
	}
	if created["name"] != "My Client" {
		t.Fatalf("name = %v", created["name"])
	}
	if prefix, _ := created["prefix"].(string); prefix == "" || !strings.HasPrefix(token, prefix) {
		t.Fatalf("prefix = %q", created["prefix"])
	}
	scopes, _ := created["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != "search" || scopes[1] != "edit" {
		t.Fatalf("scopes = %v", created["scopes"])
	}
	if _, ok := created["created_at"].(string); !ok {
		t.Fatalf("created_at = %v", created["created_at"])
	}
	if _, leaked := created["token_hash"]; leaked {
		t.Fatal("create response leaked token_hash")
	}
	snippet, _ := created["config_snippet"].(string)
	for _, want := range []string{
		`"mcpServers"`,
		`"url": "https://wiki.example.com/mcp"`,
		`"headers"`,
		`"Authorization": "Bearer ` + token + `"`,
	} {
		if !strings.Contains(snippet, want) {
			t.Errorf("config_snippet missing %q: %s", want, snippet)
		}
	}

	// Plaintext is never persisted on disk; hash is stored in the author file.
	authorRaw, err := os.ReadFile(filepath.Join(env.dir, "authors", "author-aaaaaa.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(authorRaw), token) || strings.Contains(string(authorRaw), strings.TrimPrefix(token, created["prefix"].(string))) {
		t.Fatal("author file contains plaintext MCP token")
	}
	if !strings.Contains(string(authorRaw), `"token_hash"`) {
		t.Fatal("author file missing token_hash")
	}

	// List returns metadata only; another author sees no tokens.
	rec = env.get("/api/mcp/tokens", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/tokens = %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("list Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("list is not a JSON array: %v body=%s", err, rec.Body.String())
	}
	if len(listed) != 1 || listed[0]["id"] != id || listed[0]["name"] != "My Client" {
		t.Fatalf("list = %+v", listed)
	}
	if strings.Contains(rec.Body.String(), token) || strings.Contains(rec.Body.String(), "token_hash") {
		t.Fatalf("list leaked secret: %s", rec.Body.String())
	}
	for _, bad := range []string{token, "token_hash"} {
		if strings.Contains(rec.Body.String(), bad) {
			t.Fatalf("list contains %q", bad)
		}
	}
	rec = env.get("/api/mcp/tokens", bobCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("bob list = %d", rec.Code)
	}
	var bobList []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &bobList); err != nil || len(bobList) != 0 {
		t.Fatalf("bob list = %s, %v", rec.Body.String(), err)
	}

	// Self profile shows the MCP section, server-rendered list and CSRF forms,
	// but never the plaintext token after the one-time response.
	rec = env.get("/author/author-aaaaaa", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("own profile = %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("own profile Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	body := rec.Body.String()
	for _, want := range []string{
		"MCP access",
		`action="/author/author-aaaaaa/mcp-tokens"`,
		`name="name"`,
		`name="scopes" value="search"`,
		`name="scopes" value="edit"`,
		"Generate MCP token",
		"My Client",
		created["prefix"].(string),
		`data-mcp-revoke="` + id + `"`,
		`action="/author/author-aaaaaa/mcp-tokens/` + id + `/revoke"`,
		`value="` + aliceSess.CSRFToken + `"`,
		`/static/js/mcp.js`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("own profile missing %q", want)
		}
	}
	if strings.Contains(body, token) {
		t.Fatal("own profile leaked the one-time plaintext token")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// Other authors and anonymous visitors do not see the MCP section.
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"bob", bobCookie},
		{"anonymous", nil},
	} {
		rec := env.get("/author/author-aaaaaa", tc.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s profile = %d", tc.name, rec.Code)
		}
		for _, bad := range []string{"MCP access", "mcp-token-form", "mcp-tokens", created["prefix"].(string)} {
			if strings.Contains(rec.Body.String(), bad) {
				t.Errorf("%s profile contains %q", tc.name, bad)
			}
		}
	}

	// MCP endpoint works with the bearer token (no cookie/CSRF) through the web server.
	initPayload := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	mcpReq := env.doRequest(http.MethodPost, "/mcp", initPayload, "application/json", nil, map[string]string{
		"Authorization": "Bearer " + token,
	}, "")
	if mcpReq.Code != http.StatusOK {
		t.Fatalf("/mcp initialize = %d body=%s", mcpReq.Code, mcpReq.Body.String())
	}
	if mcpReq.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("/mcp Cache-Control = %q", mcpReq.Header().Get("Cache-Control"))
	}
	if !strings.Contains(mcpReq.Body.String(), "instructions") || !strings.Contains(strings.ToLower(mcpReq.Body.String()), "value over volume") {
		t.Fatalf("/mcp initialize missing instructions: %s", mcpReq.Body.String())
	}
	// A session cookie without a bearer token is not sufficient for /mcp.
	mcpReq = env.doRequest(http.MethodPost, "/mcp", initPayload, "application/json", []*http.Cookie{aliceCookie}, nil, "")
	if mcpReq.Code != http.StatusUnauthorized {
		t.Fatalf("/mcp with cookie only = %d, want 401", mcpReq.Code)
	}
	// End-to-end smoke through the web handler: tools/list and tools/call.
	mcpReq = env.doRequest(http.MethodPost, "/mcp", []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`), "application/json", nil, map[string]string{
		"Authorization": "Bearer " + token,
	}, "")
	if mcpReq.Code != http.StatusOK || !strings.Contains(mcpReq.Body.String(), `"get_page"`) || !strings.Contains(mcpReq.Body.String(), `"edit_page"`) {
		t.Fatalf("/mcp tools/list = %d %s", mcpReq.Code, mcpReq.Body.String())
	}
	mcpReq = env.doRequest(http.MethodPost, "/mcp", []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_page","arguments":{"path":"smoke/page","title":"Smoke","content":"Smoke body."}}}`), "application/json", nil, map[string]string{
		"Authorization": "Bearer " + token,
	}, "")
	if mcpReq.Code != http.StatusOK || !strings.Contains(mcpReq.Body.String(), `"revision"`) || strings.Contains(mcpReq.Body.String(), `"isError":true`) {
		t.Fatalf("/mcp create_page = %d %s", mcpReq.Code, mcpReq.Body.String())
	}
	if rec := env.get("/smoke/page"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Smoke body.") {
		t.Fatalf("page published by MCP not rendered: %d", rec.Code)
	}

	// XSS in token labels is escaped in server-rendered HTML.
	xssRec := env.postJSON(aliceSess, aliceCookie, "/api/mcp/tokens", map[string]any{
		"name":   `<script>alert("xss")</script>`,
		"scopes": []string{"search"},
	})
	if xssRec.Code != http.StatusCreated {
		t.Fatalf("xss token create = %d body=%s", xssRec.Code, xssRec.Body.String())
	}
	rec = env.get("/author/author-aaaaaa", aliceCookie)
	body = rec.Body.String()
	if strings.Contains(body, `<script>alert("xss")</script>`) {
		t.Fatal("profile rendered unescaped script tag from token label")
	}
	if !strings.Contains(body, `&lt;script&gt;alert`) {
		t.Fatal("profile missing escaped XSS token label")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
}

func TestMCPTokenFormFallbackAndRevoke(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.baseURL = "https://wiki.example.com"
	})
	env.addAuthor("author-aaaaaa", "Alice Author")
	env.addAuthor("author-bbbbbb", "Bob Author")
	aliceSess, aliceCookie := env.sessionFor("author-aaaaaa")
	bobSess, bobCookie := env.sessionFor("author-bbbbbb")

	// Non-JS form generation returns the one-time token and config snippet.
	rec := env.postForm(aliceSess, aliceCookie, "/author/author-aaaaaa/mcp-tokens", url.Values{
		"name":   {"Form Client"},
		"scopes": {"search"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("form generate = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("form generate Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	body := rec.Body.String()
	if rec.Body.Len() == 0 {
		t.Fatal("empty form generate body")
	}
	token := mcpTokenRe.FindString(body)
	if token == "" {
		t.Fatalf("form generate body missing token: %s", body)
	}
	decoded := html.UnescapeString(body)
	for _, want := range []string{
		`id="mcp-token-value"`,
		`"url": "https://wiki.example.com/mcp"`,
		`"Authorization": "Bearer ` + token + `"`,
		"Scopes: search",
		"Form Client",
	} {
		if !strings.Contains(decoded, want) {
			t.Errorf("form generate decoded body missing %q", want)
		}
	}
	if rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("form generate content-type = %q", rec.Header().Get("Content-Type"))
	}

	// Refreshing the profile no longer exposes the plaintext token.
	rec = env.get("/author/author-aaaaaa", aliceCookie)
	if strings.Contains(rec.Body.String(), token) {
		t.Fatal("profile after form generation still contains plaintext token")
	}
	if !strings.Contains(rec.Body.String(), "Form Client") {
		t.Fatal("server-rendered token list missing generated token")
	}

	// Form validation and authorization.
	rec = env.postForm(aliceSess, aliceCookie, "/author/author-aaaaaa/mcp-tokens", url.Values{"name": {"No scope"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Select at least one valid scope") {
		t.Fatalf("form invalid scopes = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postForm(bobSess, bobCookie, "/author/author-aaaaaa/mcp-tokens", url.Values{
		"name":   {"Intruder"},
		"scopes": {"search"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("form other author = %d, want 403", rec.Code)
	}
	rec = env.postForm(nil, aliceCookie, "/author/author-aaaaaa/mcp-tokens", url.Values{
		"name":   {"No csrf"},
		"scopes": {"search"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("form missing CSRF = %d, want 403", rec.Code)
	}

	// Extract token ID from API list for revocation tests.
	rec = env.get("/api/mcp/tokens", aliceCookie)
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 1 {
		t.Fatalf("list after form generate = %s, %v", rec.Body.String(), err)
	}
	tokenID, _ := listed[0]["id"].(string)

	// Cross-author revoke through API is rejected and does not revoke.
	rec = env.postJSON(bobSess, bobCookie, "/api/mcp/tokens/"+tokenID+"/revoke", map[string]any{})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob API revoke = %d body=%s, want 404", rec.Code, rec.Body.String())
	}
	if rec := env.doRequest(http.MethodPost, "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), "application/json", nil, map[string]string{
		"Authorization": "Bearer " + token,
	}, ""); rec.Code != http.StatusOK {
		t.Fatalf("token stopped working after failed cross-author revoke: %d %s", rec.Code, rec.Body.String())
	}
	// Revoke without CSRF and via wrong method.
	rec = env.postJSON(nil, aliceCookie, "/api/mcp/tokens/"+tokenID+"/revoke", map[string]any{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("API revoke without CSRF = %d, want 403", rec.Code)
	}
	if rec := env.get("/api/mcp/tokens/"+tokenID+"/revoke", aliceCookie); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET revoke = %d, want 405", rec.Code)
	}
	if rec := env.postJSON(aliceSess, aliceCookie, "/api/mcp/tokens/mcp-0000000000000000/revoke", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("revoke missing token = %d, want 404", rec.Code)
	}

	// Cross-author form revoke is rejected.
	rec = env.postForm(bobSess, bobCookie, "/author/author-aaaaaa/mcp-tokens/"+tokenID+"/revoke", url.Values{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bob form revoke = %d, want 403", rec.Code)
	}

	// Successful API revoke immediately rejects the token on /mcp.
	rec = env.postJSON(aliceSess, aliceCookie, "/api/mcp/tokens/"+tokenID+"/revoke", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("API revoke = %d body=%s", rec.Code, rec.Body.String())
	}
	revokedBody := decodeJSONBody(t, rec)
	if revokedBody["ok"] != true {
		t.Fatalf("revoke body = %+v", revokedBody)
	}
	rec = env.doRequest(http.MethodPost, "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), "application/json", nil, map[string]string{
		"Authorization": "Bearer " + token,
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("/mcp after revoke = %d, want 401", rec.Code)
	}

	// Generate another token via API and revoke it with the non-JS form.
	rec = env.postJSON(aliceSess, aliceCookie, "/api/mcp/tokens", map[string]any{
		"name":   "Second token",
		"scopes": []string{"edit"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create second token = %d", rec.Code)
	}
	second := decodeJSONBody(t, rec)
	secondID := second["id"].(string)
	secondToken := second["token"].(string)
	rec = env.postForm(aliceSess, aliceCookie, "/author/author-aaaaaa/mcp-tokens/"+secondID+"/revoke", url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("form revoke = %d body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/author/author-aaaaaa?mcp_revoked=1" {
		t.Fatalf("form revoke Location = %q", loc)
	}
	rec = env.doRequest(http.MethodPost, "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), "application/json", nil, map[string]string{
		"Authorization": "Bearer " + secondToken,
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("/mcp after form revoke = %d, want 401", rec.Code)
	}

	// Empty state after all tokens are revoked.
	rec = env.get("/author/author-aaaaaa?mcp_revoked=1", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("profile after revoke = %d", rec.Code)
	}
	for _, want := range []string{"MCP token revoked.", "No MCP tokens yet"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("profile after revoke missing %q", want)
		}
	}
	if strings.Contains(rec.Body.String(), "Second token") || strings.Contains(rec.Body.String(), "Form Client") {
		t.Fatal("revoked tokens still listed")
	}
}

func TestMCPEndpointMethodAndScriptServing(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Author")
	_, aliceCookie := env.sessionFor("author-aaaaaa")
	_ = aliceCookie

	if rec := env.doRequest(http.MethodGet, "/mcp", nil, "", nil, nil, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp = %d, want 405", rec.Code)
	}
	if rec := env.doRequest(http.MethodDelete, "/mcp", nil, "", nil, nil, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /mcp = %d, want 405", rec.Code)
	}
	if rec := env.doRequest(http.MethodPost, "/mcp", []byte(`{}`), "application/json", nil, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /mcp no bearer = %d, want 401", rec.Code)
	}
	rec := env.doRequest(http.MethodGet, "/static/js/mcp.js", nil, "", nil, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("GET /static/js/mcp.js = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), "data-mcp-copy") {
		t.Fatal("mcp.js missing copy handler")
	}
	// Reserved mcp page paths are rejected by the page route (no page created).
	rec = env.doRequest(http.MethodPost, "/author/author-aaaaaa/mcp-tokens", []byte("name=x"), "application/x-www-form-urlencoded", nil, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated MCP form POST = %d, want 403 CSRF", rec.Code)
	}
}
