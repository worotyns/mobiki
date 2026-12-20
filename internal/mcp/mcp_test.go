package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
)

const (
	aliceID = "author-aaaaaa"
	bobID   = "author-bbbbbb"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type mcpTestEnv struct {
	t       *testing.T
	dir     string
	cfg     config.Config
	clock   *fakeClock
	logBuf  *bytes.Buffer
	wikiSvc *wiki.Service
	authSvc *auth.Service
	mcpSvc  *Service
	token   string
	tokenID string
}

func writeAuthorFile(t *testing.T, dir, id, name string) {
	t.Helper()
	record := map[string]any{
		"schema_version": auth.AuthorSchemaVersion,
		"author_id":      id,
		"display_name":   name,
		"created_at":     "2026-02-03T04:05:06Z",
		"credentials":    []any{},
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "authors", id+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newMCPTestEnv(t *testing.T) *mcpTestEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.SiteName = "Test Wiki"
	cfg.BaseURL = "http://localhost:8080"
	cfg.PageLockTTL = "15m"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config validate: %v", err)
	}
	if err := config.InitDataDir(dir); err != nil {
		t.Fatalf("InitDataDir: %v", err)
	}
	writeAuthorFile(t, dir, aliceID, "Alice Author")
	writeAuthorFile(t, dir, bobID, "Bob Author")

	pages, err := storage.NewPageStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := storage.NewDraftStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	assetsStore, err := assets.NewStore(dir, cfg.MaxAssetBytes)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	logBuf := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	wikiSvc, err := wiki.New(cfg, pages, drafts, assetsStore, wiki.WithClock(clock.Now), wiki.WithLogger(logger))
	if err != nil {
		t.Fatal(err)
	}
	if err := wikiSvc.Load(); err != nil {
		t.Fatal(err)
	}
	authSvc, err := auth.NewService(auth.Config{
		DataDir:         dir,
		SiteName:        cfg.SiteName,
		BaseURL:         cfg.BaseURL,
		SessionTTL:      time.Hour,
		InsecureCookies: true,
		Now:             clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	mcpSvc, err := New(wikiSvc, authSvc, cfg.BaseURL, WithClock(clock.Now), WithLogger(logger))
	if err != nil {
		t.Fatal(err)
	}
	env := &mcpTestEnv{
		t:       t,
		dir:     dir,
		cfg:     cfg,
		clock:   clock,
		logBuf:  logBuf,
		wikiSvc: wikiSvc,
		authSvc: authSvc,
		mcpSvc:  mcpSvc,
	}
	env.token, env.tokenID = env.tokenFor(aliceID, "Test token", []string{auth.ScopeSearch, auth.ScopeEdit})
	return env
}

func (e *mcpTestEnv) tokenFor(authorID, name string, scopes []string) (string, string) {
	e.t.Helper()
	meta, token, err := e.authSvc.CreateMCPToken(authorID, name, scopes)
	if err != nil {
		e.t.Fatalf("CreateMCPToken: %v", err)
	}
	return token, meta.ID
}

func (e *mcpTestEnv) doMCP(token string, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	e.mcpSvc.ServeHTTP(rr, req)
	return rr
}

func (e *mcpTestEnv) call(token string, method string, params any) map[string]any {
	e.t.Helper()
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		e.t.Fatal(err)
	}
	rr := e.doMCP(token, string(body))
	if rr.Code != http.StatusOK {
		e.t.Fatalf("MCP %s status = %d body=%s", method, rr.Code, rr.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("decode response: %v body=%s", err, rr.Body.String())
	}
	return resp
}

func (e *mcpTestEnv) callTool(token, tool string, args map[string]any) (map[string]any, string, bool) {
	e.t.Helper()
	payload := map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}}
	body, err := json.Marshal(payload)
	if err != nil {
		e.t.Fatal(err)
	}
	rr := e.doMCP(token, string(body))
	if rr.Code != http.StatusOK {
		e.t.Fatalf("tools/call %s status = %d body=%s", tool, rr.Code, rr.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("decode response: %v body=%s", err, rr.Body.String())
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		e.t.Fatalf("tools/call %s missing result: %s", tool, rr.Body.String())
	}
	isError, _ := result["isError"].(bool)
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		e.t.Fatalf("tools/call %s missing content: %s", tool, rr.Body.String())
	}
	first, _ := content[0].(map[string]any)
	text, _ := first["text"].(string)
	structured, _ := result["structuredContent"].(map[string]any)
	return structured, text, isError
}

func TestMCPAuthAndHTTPMethods(t *testing.T) {
	env := newMCPTestEnv(t)

	// Missing/invalid bearer tokens are rejected with 401 and WWW-Authenticate.
	for _, token := range []string{"", "bogus", "mobiki_mcp_mcp-0000000000000000_wrongsecretwrongsecret"} {
		rr := env.doMCP(token, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("token %q status = %d, want 401", token, rr.Code)
		}
		if rr.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("WWW-Authenticate = %q", rr.Header().Get("WWW-Authenticate"))
		}
		if rr.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", rr.Header().Get("Cache-Control"))
		}
		if !json.Valid(rr.Body.Bytes()) {
			t.Fatalf("401 body not JSON: %s", rr.Body.String())
		}
	}

	// Method handling.
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
		req := httptest.NewRequest(method, "/mcp", nil)
		rr := httptest.NewRecorder()
		env.mcpSvc.ServeHTTP(rr, req)
		if rr.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /mcp = %d, want 405", method, rr.Code)
		}
		if rr.Header().Get("Allow") != "POST" {
			t.Fatalf("%s Allow = %q, want POST", method, rr.Header().Get("Allow"))
		}
	}

	// Revoked token stops working immediately.
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+env.token)
	rr := httptest.NewRecorder()
	env.mcpSvc.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("valid token ping = %d body=%s", rr.Code, rr.Body.String())
	}
	if err := env.authSvc.RevokeMCPToken(aliceID, env.tokenID); err != nil {
		t.Fatal(err)
	}
	rr = env.doMCP(env.token, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401", rr.Code)
	}
}

func TestMCPInitializeInstructionsAndProtocol(t *testing.T) {
	env := newMCPTestEnv(t)
	searchToken, _ := env.tokenFor(aliceID, "Search only", []string{auth.ScopeSearch})
	editToken, _ := env.tokenFor(aliceID, "Edit only", []string{auth.ScopeEdit})

	var instructions []string
	for _, token := range []string{env.token, searchToken, editToken} {
		resp := env.call(token, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
		result, ok := resp["result"].(map[string]any)
		if !ok {
			t.Fatalf("initialize missing result: %+v", resp)
		}
		if result["protocolVersion"] != "2024-11-05" {
			t.Fatalf("protocolVersion = %v", result["protocolVersion"])
		}
		serverInfo, _ := result["serverInfo"].(map[string]any)
		if serverInfo["name"] != "mobiki" {
			t.Fatalf("serverInfo = %+v", serverInfo)
		}
		caps, _ := result["capabilities"].(map[string]any)
		if _, ok := caps["tools"]; !ok {
			t.Fatalf("capabilities = %+v", caps)
		}
		text, _ := result["instructions"].(string)
		if strings.TrimSpace(text) == "" {
			t.Fatal("empty initialize instructions")
		}
		if strings.Contains(text, token) || strings.Contains(text, "mobiki_mcp_mcp-") {
			t.Fatal("instructions leaked a token")
		}
		instructions = append(instructions, text)
	}
	if instructions[0] != instructions[1] || instructions[1] != instructions[2] {
		t.Fatal("initialize instructions must not depend on token or scopes")
	}
	instr := instructions[0]
	required := []string{
		"value over volume", "concise", "high-signal", "pad", "padding",
		"get_page", "voice", "tone", "terminology", "language", "heading structure",
		"formatting", "links", "minimal", "smallest", "search_page", "index",
		"avoid duplication", "wiki links", "do not invent facts", "fabricat",
		"expected_revision", "preserve", "author's style", "read before edit",
	}
	lower := strings.ToLower(instr)
	for _, want := range required {
		if !strings.Contains(lower, strings.ToLower(want)) {
			t.Errorf("instructions missing %q", want)
		}
	}

	// notifications/initialized is accepted as an empty 202 notification.
	rr := env.doMCP(env.token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rr.Code != http.StatusAccepted || rr.Body.Len() != 0 {
		t.Fatalf("notifications/initialized = %d body=%q", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("notification Cache-Control = %q", rr.Header().Get("Cache-Control"))
	}

	// ping returns an empty object result.
	ping := env.call(env.token, "ping", nil)
	if result, ok := ping["result"].(map[string]any); !ok || len(result) != 0 {
		t.Fatalf("ping result = %+v", ping)
	}

	// Bad JSON, unknown method, invalid params and missing params produce JSON-RPC errors.
	rr = env.doMCP(env.token, `{not json`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d", rr.Code)
	}
	var parseErr map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &parseErr); err != nil {
		t.Fatal(err)
	}
	errObj, _ := parseErr["error"].(map[string]any)
	if errObj["code"].(float64) != -32700 {
		t.Fatalf("parse error code = %v", errObj["code"])
	}
	for _, tc := range []struct {
		body string
		code float64
	}{
		{`{"jsonrpc":"2.0","id":2,"method":"no/such"}`, -32601},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call"}`, -32602},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"nope","arguments":{}}}`, -32602},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_page","arguments":[]}}`, -32602},
		{`{"jsonrpc":"2.0","id":2,"method":"ping","jsonrpc":"1.0"}`, -32600},
		{`{"id":2,"method":"ping"}`, -32600},
	} {
		rr := env.doMCP(env.token, tc.body)
		if rr.Code != http.StatusOK {
			t.Fatalf("error body status = %d body=%s", rr.Code, rr.Body.String())
		}
		var resp map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode error response: %v", err)
		}
		e, _ := resp["error"].(map[string]any)
		if code, _ := e["code"].(float64); code != tc.code {
			t.Errorf("body %s error code = %v, want %v (resp=%s)", tc.body, e["code"], tc.code, rr.Body.String())
		}
	}
}

func TestMCPToolsListScopeFilteringAndDescriptions(t *testing.T) {
	env := newMCPTestEnv(t)
	searchToken, _ := env.tokenFor(aliceID, "Search only", []string{auth.ScopeSearch})
	editToken, _ := env.tokenFor(aliceID, "Edit only", []string{auth.ScopeEdit})

	namesFor := func(token string) map[string]string {
		resp := env.call(token, "tools/list", nil)
		result, _ := resp["result"].(map[string]any)
		tools, _ := result["tools"].([]any)
		out := make(map[string]string, len(tools))
		for _, raw := range tools {
			tool, _ := raw.(map[string]any)
			name, _ := tool["name"].(string)
			desc, _ := tool["description"].(string)
			schema, _ := tool["inputSchema"].(map[string]any)
			if schema["type"] != "object" {
				t.Errorf("tool %s schema = %+v", name, schema)
			}
			out[name] = desc
		}
		return out
	}

	searchTools := namesFor(searchToken)
	if len(searchTools) != 3 {
		t.Fatalf("search-only tools = %v", searchTools)
	}
	for _, name := range []string{"get_page", "search_page", "index"} {
		if _, ok := searchTools[name]; !ok {
			t.Errorf("search-only token missing %s", name)
		}
	}
	for _, name := range []string{"create_page", "edit_page"} {
		if _, ok := searchTools[name]; ok {
			t.Errorf("search-only token must not see %s", name)
		}
	}
	editTools := namesFor(editToken)
	if len(editTools) != 2 {
		t.Fatalf("edit-only tools = %v", editTools)
	}
	for _, name := range []string{"create_page", "edit_page"} {
		if _, ok := editTools[name]; !ok {
			t.Errorf("edit-only token missing %s", name)
		}
	}
	allToolsMap := namesFor(env.token)
	if len(allToolsMap) != 5 {
		t.Fatalf("both-scope tools = %v", allToolsMap)
	}

	// Tool descriptions carry practical writing guidance.
	createDesc := strings.ToLower(allToolsMap["create_page"])
	for _, want := range []string{"value over volume", "concise", "high-signal", "padding", "duplicate", "style", "language", "invent", "fabricat", "concrete"} {
		if !strings.Contains(createDesc, want) {
			t.Errorf("create_page description missing %q", want)
		}
	}
	editDesc := strings.ToLower(allToolsMap["edit_page"])
	for _, want := range []string{"get_page", "preserve", "style", "voice", "tone", "terminology", "language", "heading structure", "formatting", "links", "minimal", "smallest", "expected_revision", "conflict", "padding", "fabricated"} {
		if !strings.Contains(editDesc, want) {
			t.Errorf("edit_page description missing %q", want)
		}
	}
	for _, name := range []string{"get_page", "search_page", "index"} {
		desc := strings.ToLower(allToolsMap[name])
		if !strings.Contains(desc, "convention") && !strings.Contains(desc, "style") && !strings.Contains(desc, "duplicat") {
			t.Errorf("%s description missing convention/style/duplicate guidance: %q", name, desc)
		}
	}

	// Server-side scope enforcement: search token cannot create or edit, edit token cannot read.
	_, text, isErr := env.callTool(searchToken, "create_page", map[string]any{"path": "docs/denied", "title": "Denied"})
	if !isErr || !strings.Contains(strings.ToLower(text), "permission denied") || !strings.Contains(text, "edit") {
		t.Fatalf("search token create_page result: isError=%v text=%q", isErr, text)
	}
	if _, err := env.wikiSvc.GetPage("docs/denied"); err == nil {
		t.Fatal("permission-denied create_page still created a page")
	}
	_, text, isErr = env.callTool(editToken, "get_page", map[string]any{"path": "docs/denied"})
	if !isErr || !strings.Contains(strings.ToLower(text), "permission denied") || !strings.Contains(text, "search") {
		t.Fatalf("edit token get_page result: isError=%v text=%q", isErr, text)
	}

	// Invalid tool arguments and missing page return readable isError results.
	_, text, isErr = env.callTool(env.token, "get_page", map[string]any{})
	if !isErr || !strings.Contains(text, "path is required") {
		t.Fatalf("get_page missing path = %v %q", isErr, text)
	}
	_, text, isErr = env.callTool(env.token, "get_page", map[string]any{"path": "does/not-exist"})
	if !isErr || !strings.Contains(strings.ToLower(text), "not found") {
		t.Fatalf("get_page missing page = %v %q", isErr, text)
	}
}

func TestMCPToolsWorkflowWithWiki(t *testing.T) {
	env := newMCPTestEnv(t)

	// create_page publishes revision 1 with stable block IDs, authorship and indexes.
	content := "# Hello\n\nFirst paragraph.\n\n- item one\n- item two\n"
	created, text, isErr := env.callTool(env.token, "create_page", map[string]any{
		"path":    "docs/hello",
		"title":   "Hello Page",
		"content": content,
		"tags":    []string{"docs", "test"},
	})
	if isErr {
		t.Fatalf("create_page failed: %s", text)
	}
	if created["path"] != "docs/hello" || created["title"] != "Hello Page" || created["revision"].(float64) != 1 {
		t.Fatalf("create result = %+v", created)
	}
	if created["url"] != "http://localhost:8080/docs/hello" {
		t.Fatalf("create url = %v", created["url"])
	}
	if created["author"] != "Alice Author" || created["updated_by"] != aliceID {
		t.Fatalf("create authorship = %+v", created)
	}
	if created["page_id"] == "" || created["page_id"] == nil {
		t.Fatalf("create missing page_id: %+v", created)
	}

	view, err := env.wikiSvc.GetPage("docs/hello")
	if err != nil {
		t.Fatalf("GetPage after create: %v", err)
	}
	if view.Snapshot.Meta.CreatedBy != aliceID || view.Snapshot.Meta.UpdatedBy != aliceID {
		t.Fatalf("meta authors = %+v", view.Snapshot.Meta)
	}
	if len(view.Snapshot.Meta.Blocks) != 3 {
		t.Fatalf("block count = %d, want 3", len(view.Snapshot.Meta.Blocks))
	}
	originalBlockIDs := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, block := range view.Snapshot.Meta.Blocks {
		if !strings.HasPrefix(block.ID, "block-") || seenIDs[block.ID] {
			t.Fatalf("invalid/duplicate block id %q", block.ID)
		}
		if block.CreatedBy != aliceID || block.UpdatedBy != aliceID {
			t.Fatalf("block author = %+v", block)
		}
		seenIDs[block.ID] = true
		originalBlockIDs[block.ID] = true
	}

	// get_page returns Markdown content, metadata and URL.
	got, text, isErr := env.callTool(env.token, "get_page", map[string]any{"path": "docs/hello"})
	if isErr {
		t.Fatalf("get_page failed: %s", text)
	}
	if got["title"] != "Hello Page" || got["path"] != "docs/hello" || got["revision"].(float64) != 1 {
		t.Fatalf("get_page = %+v", got)
	}
	if got["author"] != "Alice Author" || got["updated_by"] != aliceID {
		t.Fatalf("get_page author = %+v", got)
	}
	if !strings.Contains(got["content"].(string), "# Hello") || !strings.Contains(got["content"].(string), "First paragraph.") {
		t.Fatalf("get_page content = %q", got["content"])
	}
	if got["url"] != "http://localhost:8080/docs/hello" {
		t.Fatalf("get_page url = %v", got["url"])
	}
	if tags, _ := got["tags"].([]any); len(tags) != 2 || tags[0] != "docs" {
		t.Fatalf("get_page tags = %v", got["tags"])
	}

	// Search and index reflect publication.
	search, _, isErr := env.callTool(env.token, "search_page", map[string]any{"query": "First paragraph"})
	if isErr {
		t.Fatalf("search_page failed")
	}
	results, _ := search["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("search results = %+v", search)
	}
	hit, _ := results[0].(map[string]any)
	if hit["path"] != "docs/hello" || hit["revision"].(float64) != 1 || hit["excerpt"] == "" || hit["score"].(float64) <= 0 {
		t.Fatalf("search hit = %+v", hit)
	}

	idx, _, isErr := env.callTool(env.token, "index", map[string]any{})
	if isErr {
		t.Fatalf("index failed")
	}
	sections, _ := idx["sections"].([]any)
	if len(sections) != 1 {
		t.Fatalf("index sections = %+v", idx)
	}
	section, _ := sections[0].(map[string]any)
	if section["path"] != "docs" || section["total_pages"].(float64) != 1 {
		t.Fatalf("index section = %+v", section)
	}
	pages, _ := idx["pages"].([]any)
	if len(pages) != 1 {
		t.Fatalf("index pages = %+v", pages)
	}
	pageEntry, _ := pages[0].(map[string]any)
	if pageEntry["path"] != "docs/hello" || pageEntry["title"] != "Hello Page" || pageEntry["revision"].(float64) != 1 {
		t.Fatalf("index page = %+v", pageEntry)
	}
	idxPrefix, _, isErr := env.callTool(env.token, "index", map[string]any{"prefix": "docs"})
	if isErr {
		t.Fatalf("index prefix failed")
	}
	if pages, _ := idxPrefix["pages"].([]any); len(pages) != 1 {
		t.Fatalf("index prefix pages = %+v", idxPrefix)
	}
	if _, text, isErr = env.callTool(env.token, "index", map[string]any{"prefix": "Bad Path"}); !isErr || !strings.Contains(text, "Invalid prefix") {
		t.Fatalf("invalid index prefix = %v %q", isErr, text)
	}

	// edit_page publishes revision 2, preserves stable block IDs for unchanged blocks.
	updatedContent := "# Hello updated\n\nFirst paragraph.\n\nSecond paragraph.\n\n- item one\n- item two\n"
	edited, text, isErr := env.callTool(env.token, "edit_page", map[string]any{
		"path":              "docs/hello",
		"content":           updatedContent,
		"title":             "Updated Title",
		"tags":              []string{"docs"},
		"expected_revision": 1,
	})
	if isErr {
		t.Fatalf("edit_page failed: %s", text)
	}
	if edited["revision"].(float64) != 2 || edited["title"] != "Updated Title" || edited["path"] != "docs/hello" {
		t.Fatalf("edit result = %+v", edited)
	}
	view, err = env.wikiSvc.GetPage("docs/hello")
	if err != nil {
		t.Fatal(err)
	}
	if view.Snapshot.Revision != 2 || view.Snapshot.Meta.UpdatedBy != aliceID || view.Snapshot.Meta.CreatedBy != aliceID {
		t.Fatalf("updated meta = %+v rev=%d", view.Snapshot.Meta, view.Snapshot.Revision)
	}
	if len(view.Snapshot.Meta.Blocks) != 4 {
		t.Fatalf("updated block count = %d", len(view.Snapshot.Meta.Blocks))
	}
	// The unchanged paragraph and list keep their deterministic block IDs.
	newIDs := map[string]bool{}
	for _, block := range view.Snapshot.Meta.Blocks {
		newIDs[block.ID] = true
	}
	// Original paragraph was the second block; original list the third.
	if !newIDs[view.Snapshot.Meta.Blocks[0].ID] || !newIDs[view.Snapshot.Meta.Blocks[2].ID] {
		t.Fatalf("block ids not assigned consistently: %+v", view.Snapshot.Meta.Blocks)
	}
	if !originalBlockIDs[view.Snapshot.Meta.Blocks[1].ID] || !originalBlockIDs[view.Snapshot.Meta.Blocks[3].ID] {
		t.Fatalf("unchanged block ids were not preserved: new=%+v old=%+v", view.Snapshot.Meta.Blocks, originalBlockIDs)
	}
	history, err := env.wikiSvc.History("docs/hello")
	if err != nil || len(history) != 2 {
		t.Fatalf("history = %d, %v", len(history), err)
	}
	mcpSearch, _, _ := env.callTool(env.token, "search_page", map[string]any{"query": "Second paragraph"})
	if results, _ := mcpSearch["results"].([]any); len(results) != 1 {
		t.Fatalf("search after edit = %+v", mcpSearch)
	}

	// Stale expected_revision fails with a conflict and leaves the page untouched.
	before, err := env.wikiSvc.GetPage("docs/hello")
	if err != nil {
		t.Fatal(err)
	}
	_, text, isErr = env.callTool(env.token, "edit_page", map[string]any{
		"path":              "docs/hello",
		"content":           "# Should not apply\n",
		"expected_revision": 1,
	})
	if !isErr || !strings.Contains(strings.ToLower(text), "revision conflict") || !strings.Contains(text, "expected revision 1") || !strings.Contains(text, "current revision is 2") {
		t.Fatalf("stale edit result = %v %q", isErr, text)
	}
	after, err := env.wikiSvc.GetPage("docs/hello")
	if err != nil {
		t.Fatal(err)
	}
	if after.Snapshot.Revision != before.Snapshot.Revision || after.Snapshot.Content != before.Snapshot.Content {
		t.Fatal("stale edit modified the page")
	}
	if _, ok := env.wikiSvc.LockStatusByPath("docs/hello"); ok {
		t.Fatal("stale edit left an active lock behind")
	}

	// Edit without expected_revision uses the current revision.
	edited3, text, isErr := env.callTool(env.token, "edit_page", map[string]any{
		"path":    "docs/hello",
		"content": updatedContent + "\nThird edit.\n",
	})
	if isErr || edited3["revision"].(float64) != 3 {
		t.Fatalf("edit without expected_revision = %+v %q", edited3, text)
	}

	// Active lock held by another author blocks edit_page without overwriting.
	otherSession, err := env.wikiSvc.OpenEditor("docs/hello", bobID)
	if err != nil {
		t.Fatalf("OpenEditor other author: %v", err)
	}
	_, text, isErr = env.callTool(env.token, "edit_page", map[string]any{
		"path":    "docs/hello",
		"content": "# Overwrite attempt\n",
	})
	if !isErr || !strings.Contains(strings.ToLower(text), "locked") {
		t.Fatalf("locked edit result = %v %q", isErr, text)
	}
	current, err := env.wikiSvc.GetPage("docs/hello")
	if err != nil || current.Snapshot.Revision != 3 || strings.Contains(current.Snapshot.Content, "Overwrite attempt") {
		t.Fatal("locked edit modified the page")
	}
	if err := env.wikiSvc.AbortEditor(otherSession.PageID, bobID, otherSession.LockToken); err != nil {
		t.Fatalf("AbortEditor other: %v", err)
	}

	// create_page rejects duplicates, reserved paths and locked paths.
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"duplicate", map[string]any{"path": "docs/hello", "title": "Dup"}, "already exists"},
		{"reserved", map[string]any{"path": "mcp/foo", "title": "Reserved"}, "invalid page path"},
		{"invalid title", map[string]any{"path": "docs/notitle"}, "title is required"},
	} {
		_, text, isErr := env.callTool(env.token, "create_page", tc.args)
		if !isErr || !strings.Contains(strings.ToLower(text), tc.want) {
			t.Errorf("%s create_page = %v %q, want %q", tc.name, isErr, text, tc.want)
		}
	}
	lockedSession, err := env.wikiSvc.StartNewPage("docs/locked", bobID, "Locked")
	if err != nil {
		t.Fatalf("StartNewPage other: %v", err)
	}
	_, text, isErr = env.callTool(env.token, "create_page", map[string]any{"path": "docs/locked", "title": "Locked"})
	if !isErr || !strings.Contains(strings.ToLower(text), "locked") {
		t.Fatalf("locked create_page = %v %q", isErr, text)
	}
	if _, err := env.wikiSvc.GetPage("docs/locked"); err == nil {
		t.Fatal("locked create_page created a page")
	}
	if err := env.wikiSvc.AbortEditor(lockedSession.PageID, bobID, lockedSession.LockToken); err != nil {
		t.Fatalf("AbortEditor locked: %v", err)
	}

	// Invalid document content is rejected and cleans up draft and lock.
	badContent := "<!-- block:block-dupe -->\nOne\n\n<!-- block:block-dupe -->\nTwo\n"
	_, text, isErr = env.callTool(env.token, "create_page", map[string]any{
		"path":    "docs/bad",
		"title":   "Bad",
		"content": badContent,
	})
	if !isErr || !strings.Contains(strings.ToLower(text), "invalid document") {
		t.Fatalf("create invalid content = %v %q", isErr, text)
	}
	if _, err := env.wikiSvc.GetPage("docs/bad"); err == nil {
		t.Fatal("invalid create_page published a page")
	}
	if _, ok := env.wikiSvc.LockStatusByPath("docs/bad"); ok {
		t.Fatal("failed create_page left an active lock")
	}
	if entries, err := os.ReadDir(filepath.Join(env.dir, "drafts")); err == nil && len(entries) != 0 {
		t.Fatalf("failed create_page left drafts: %v", entries)
	}
	_, text, isErr = env.callTool(env.token, "edit_page", map[string]any{
		"path":    "docs/hello",
		"content": badContent,
	})
	if !isErr || !strings.Contains(strings.ToLower(text), "invalid document") {
		t.Fatalf("edit invalid content = %v %q", isErr, text)
	}
	if _, ok := env.wikiSvc.LockStatusByPath("docs/hello"); ok {
		t.Fatal("failed edit_page left an active lock")
	}
	current, err = env.wikiSvc.GetPage("docs/hello")
	if err != nil || current.Snapshot.Revision != 3 {
		t.Fatal("failed edit_page changed the page")
	}

	// Content containing HTML/JS stays data inside valid JSON (no raw XSS in JSON).
	xssContent := "Hello <script>alert(\"xss\")</script> & <b>bold</b>"
	_, _, isErr = env.callTool(env.token, "create_page", map[string]any{
		"path":    "docs/xss",
		"title":   "XSS <script>alert(1)</script>",
		"content": xssContent,
	})
	if isErr {
		t.Fatal("xss create_page failed")
	}
	payload := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"get_page","arguments":{"path":"docs/xss"}}}`
	rr := env.doMCP(env.token, payload)
	if rr.Code != http.StatusOK || !json.Valid(rr.Body.Bytes()) {
		t.Fatalf("xss get_page response invalid JSON: %d %s", rr.Code, rr.Body.String())
	}
	if bytes.Contains(rr.Body.Bytes(), []byte("<script>")) {
		t.Fatalf("raw script tag present in MCP JSON body: %s", rr.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	result, _ := resp["result"].(map[string]any)
	structured, _ := result["structuredContent"].(map[string]any)
	content = structured["content"].(string)
	if !strings.Contains(content, "alert") || !strings.Contains(content, "bold") || strings.Contains(content, "<script>") {
		t.Fatalf("xss content was not safely preserved as text: %q", content)
	}

	// No plaintext token in logs or anywhere on disk.
	if strings.Contains(env.logBuf.String(), env.token) {
		t.Fatal("plaintext token appeared in logs")
	}
	secret := strings.TrimPrefix(env.token, "mobiki_mcp_"+env.tokenID+"_")
	if secret == "" {
		t.Fatal("could not derive token secret")
	}
	err = filepath.Walk(env.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(env.token)) || bytes.Contains(data, []byte(secret)) {
			return fmt.Errorf("plaintext token secret found in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Successful tool calls updated last_used_at.
	list, err := env.authSvc.ListMCPTokens(aliceID)
	if err != nil {
		t.Fatal(err)
	}
	foundUsed := false
	for _, tok := range list {
		if tok.ID == env.tokenID && tok.LastUsedAt != nil {
			foundUsed = true
		}
	}
	if !foundUsed {
		t.Fatal("last_used_at was not recorded for used token")
	}
}

func TestMCPGetPageCorruptAndConcurrentRequests(t *testing.T) {
	env := newMCPTestEnv(t)
	_, _, isErr := env.callTool(env.token, "create_page", map[string]any{
		"path":    "docs/concurrent",
		"title":   "Concurrent",
		"content": "Initial body.\n",
	})
	if isErr {
		t.Fatal("seed create_page failed")
	}

	// Corrupt page data is reported as a readable tool error.
	brokenDir := filepath.Join(env.dir, "pages", "docs", "broken")
	if err := os.MkdirAll(brokenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brokenDir, "current.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.wikiSvc.RebuildIndexes(); err != nil {
		t.Fatal(err)
	}
	_, text, isErr := env.callTool(env.token, "get_page", map[string]any{"path": "docs/broken"})
	if !isErr || !strings.Contains(strings.ToLower(text), "corrupt") {
		t.Fatalf("corrupt get_page = %v %q", isErr, text)
	}

	// Concurrent read/auth requests are race-free.
	initBody := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := env.doMCP(env.token, initBody)
			if rr.Code != http.StatusOK {
				errs <- fmt.Errorf("status %d", rr.Code)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
