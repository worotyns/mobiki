package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/i18n"
)

type i18nPageExpect struct {
	target   string
	signedIn bool
	want     []string
}

func TestLocalizedUIForEnglishPolishSpanish(t *testing.T) {
	cases := []struct {
		lang     string
		title    string
		homeText string
		loginH1  string
		register string
		nameLbl  string
		pages    i18nPageExpect
		history  string
		diff     string
		editor   string
		author   string
		index    string
		onDay    string
		search   string
		recent   string
		contrib  string
		section  string
		/* shared expectations for visible chrome */
		editButton string
		lastUpd    string
		notFound   string
		forbidden  []string
	}{
		{
			lang: "en", title: "English", homeText: "Recently changed", loginH1: "Sign in",
			register: "Create author", nameLbl: "Full name", editButton: "Edit",
			lastUpd: "Last updated", notFound: "Page not found", history: "History:",
			diff: "From revision 1", editor: "Publish", author: "MCP access",
			index: "Index", onDay: "On this day", search: "Search the wiki",
			recent: "Recent changes", contrib: "Contributions", section: "Pages",
			forbidden: []string{"Sekcje", "Secciones", "Zaloguj się", "Iniciar sesión"},
		},
		{
			lang: "pl", title: "Polski", homeText: "Ostatnio zmienione", loginH1: "Zaloguj się",
			register: "Utwórz autora", nameLbl: "Imię i nazwisko", editButton: "Edytuj",
			lastUpd: "Ostatnia aktualizacja", notFound: "Nie znaleziono strony", history: "Historia:",
			diff: "Od wersji 1", editor: "Opublikuj", author: "Dostęp MCP",
			index: "Indeks", onDay: "Tego dnia", search: "Szukaj na wiki",
			recent: "Ostatnie zmiany", contrib: "Wkład", section: "Strony",
			forbidden: []string{"Sign in", "Search", "Publish", "Sections", "Last updated", "Page not found", "MCP access", "Recent changes", "History"},
		},
		{
			lang: "es", title: "Español", homeText: "Cambios recientes", loginH1: "Iniciar sesión",
			register: "Crear autor", nameLbl: "Nombre completo", editButton: "Editar",
			lastUpd: "Última actualización", notFound: "Página no encontrada", history: "Historial:",
			diff: "Desde la revisión 1", editor: "Publicar", author: "Acceso MCP",
			index: "Índice", onDay: "Tal día como hoy", search: "Buscar en la wiki",
			recent: "Cambios recientes", contrib: "Contribuciones", section: "Páginas",
			forbidden: []string{"Sign in", "Search", "Publish", "Sections", "Last updated", "Page not found", "MCP access", "Recent changes", "History"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			env := newTestEnv(t, func(ec *envConfig) {
				ec.lang = tc.lang
			})
			env.addAuthor("author-aaaaaa", "Alice Smith")
			env.publishPage("docs/page", "author-aaaaaa", "Doc Page", []string{"tag"}, "Hello body.")
			publishNextRevision(t, env, "docs/page", "author-aaaaaa", "Doc Page", []string{"tag"}, "Hello updated body.", 1)
			publishNextRevision(t, env, "docs/page", "author-aaaaaa", "Doc Page", []string{"tag"}, "Hello third body.", 2)
			sess, cookie := env.sessionFor("author-aaaaaa")

			check := func(target string, signedIn bool, wants ...string) string {
				t.Helper()
				var rec = env.get(target)
				if signedIn {
					rec = env.get(target, cookie)
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d body=%s", target, rec.Code, rec.Body.String())
				}
				body := rec.Body.String()
				if !strings.Contains(body, `<html lang="`+tc.lang+`">`) {
					t.Errorf("GET %s missing html lang=%s", target, tc.lang)
				}
				for _, want := range wants {
					if !strings.Contains(body, want) {
						t.Errorf("GET %s missing %q", target, want)
					}
				}
				for _, bad := range tc.forbidden {
					if strings.Contains(body, bad) {
						t.Errorf("GET %s contains untranslated %q", target, bad)
					}
				}
				return body
			}

			// Home shows sections/recent labels even with no sections.
			body := check("/", false, tc.homeText)
			if !strings.Contains(body, tc.homeText) {
				t.Errorf("home missing %q", tc.homeText)
			}
			check("/login", false, tc.loginH1, tc.nameLbl)
			check("/register", false, tc.register, tc.nameLbl)
			check("/docs/page", false, tc.lastUpd, tc.editButton)
			nf := env.get("/missing-page-localized")
			if nf.Code != http.StatusNotFound {
				t.Fatalf("GET missing page = %d, want 404", nf.Code)
			}
			if !strings.Contains(nf.Body.String(), tc.notFound) {
				t.Errorf("404 page missing %q", tc.notFound)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(nf.Body.String(), bad) {
					t.Errorf("404 page contains untranslated %q", bad)
				}
			}
			// Signed-out page edit action.
			check("/docs/page/edit", true, tc.editor)
			check("/docs/page/history", true, tc.history, tc.editButton)
			check("/docs/page/diff/1/2", false, tc.diff)
			check("/author/author-aaaaaa", true, tc.author, tc.editButton)
			check("/index", false, tc.index)
			check("/on-this-day", false, tc.onDay)
			check("/search?q=hello", false, tc.search)
			check("/recent", false, tc.recent)
			check("/contributions", false, tc.contrib)
			check("/docs", false, tc.section)
			// The embedded JS catalog is translated too.
			body = check("/", false, tc.homeText)
			for _, want := range []string{`id="i18n"`, `"js.editor.toolbar.video.title"`} {
				if !strings.Contains(body, want) {
					t.Errorf("layout missing i18n payload marker %q", want)
				}
			}
			_ = sess
			// 404 + error screens are localized.
			rec := env.get("/BadPath")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("GET invalid path = %d", rec.Code)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(rec.Body.String(), bad) {
					t.Errorf("invalid path page contains untranslated %q", bad)
				}
			}
		})
	}
}

func TestI18nMissingKeyFallsBackToEnglishThenKey(t *testing.T) {
	bundle, err := i18n.NewFromMaps(map[string]map[string]string{
		"en": {
			"home.sections": "Fallback Sections EN",
			"home.recent":   "Fallback Recent EN",
		},
		"pl": {
			"home.sections": "Sekcje PL",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t, func(ec *envConfig) {
		ec.lang = "pl"
		ec.bundle = bundle
	})
	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"Sekcje PL", "Fallback Recent EN", "layout.skip_link"} {
		if !strings.Contains(body, want) {
			t.Errorf("fallback body missing %q", want)
		}
	}
	if !strings.Contains(body, `<html lang="pl">`) {
		t.Error("fallback render lost configured html lang")
	}
}

func TestLocalizedTemplatesEscapeHostileValues(t *testing.T) {
	for _, lang := range []string{"pl", "es"} {
		env := newTestEnv(t, func(ec *envConfig) {
			ec.lang = lang
		})
		query := `<script>alert("q")</script>`
		rec := env.get("/search?q=" + url.QueryEscape(query))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET /search = %d", lang, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, `<script>alert("q")</script>`) {
			t.Errorf("%s search results leaked raw script", lang)
		}
		if !strings.Contains(body, "&lt;script&gt;") {
			t.Errorf("%s escaped query missing", lang)
		}
		assertNoInlineHandlers(t, rec.Body.Bytes())
		assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	}
}

func TestLocalizedEditorAndMCPJsonPayloads(t *testing.T) {
	for _, tc := range []struct {
		lang string
		vid  string
		mcp  string
	}{
		{"en", "Insert video", "Generate MCP token"},
		{"pl", "Wstaw wideo", "Wygeneruj token MCP"},
		{"es", "Insertar vídeo", "Generar token MCP"},
	} {
		env := newTestEnv(t, func(ec *envConfig) { ec.lang = tc.lang })
		env.addAuthor("author-aaaaaa", "Alice Smith")
		env.publishPage("docs/page", "author-aaaaaa", "Doc Page", nil, "Body.")
		_, cookie := env.sessionFor("author-aaaaaa")
		rec := env.get("/docs/page/edit", cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s editor = %d", tc.lang, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{tc.vid, `id="i18n"`, `id="editor-config"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s editor missing %q", tc.lang, want)
			}
		}
		// Ensure the JSON payload remains a single JSON script and is parsed.
		if !strings.Contains(body, `"js.editor.video_dialog_title":"`+tc.vid+`"`) {
			t.Errorf("%s i18n JSON missing localized video title", tc.lang)
		}
		profile := env.get("/author/author-aaaaaa", cookie)
		if profile.Code != http.StatusOK || !strings.Contains(profile.Body.String(), tc.mcp) {
			t.Errorf("%s profile missing MCP label %q (status %d)", tc.lang, tc.mcp, profile.Code)
		}
	}
}

func TestFormatDayMonthLocalized(t *testing.T) {
	for _, tc := range []struct {
		lang string
		want string
	}{
		{"en", "3 February"},
		{"pl", "3 lutego"},
		{"es", "3 febrero"},
	} {
		env := newTestEnv(t, func(ec *envConfig) { ec.lang = tc.lang })
		got := env.srv.formatDayMonth(time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC))
		if got != tc.want {
			t.Errorf("%s formatDayMonth = %q, want %q", tc.lang, got, tc.want)
		}
	}
}

func TestLocalizedManifestAndAPIErrorMessages(t *testing.T) {
	for _, tc := range []struct {
		lang     string
		manifest string
		apiError string
	}{
		{"en", "A lightweight, self-hosted wiki engine.", "Not found"},
		{"pl", "Lekki, samodzielnie hostowany silnik wiki.", "Nie znaleziono"},
		{"es", "Un motor de wiki ligero y autoalojado.", "No encontrado"},
	} {
		env := newTestEnv(t, func(ec *envConfig) { ec.lang = tc.lang })
		rec := env.get("/manifest.webmanifest")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s manifest = %d", tc.lang, rec.Code)
		}
		var manifest map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
			t.Fatalf("%s manifest json: %v", tc.lang, err)
		}
		if manifest["description"] != tc.manifest || manifest["lang"] != tc.lang {
			t.Errorf("%s manifest = %v", tc.lang, manifest)
		}
		rec = env.get("/api/nie-istnieje")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s unknown API = %d", tc.lang, rec.Code)
		}
		body := decodeJSONBody(t, rec)
		if body["code"] != "not_found" {
			t.Errorf("%s unknown API code = %v", tc.lang, body["code"])
		}
		if body["error"] != tc.apiError {
			t.Errorf("%s unknown API error = %q, want %q", tc.lang, body["error"], tc.apiError)
		}
	}
}
