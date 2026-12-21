package server

import (
	"bytes"
	htmlTemplate "html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// The global html/text template sets can only be parsed before their first
// execution (html/template locks a set once it has run), so the tests that go
// through the handlers share a single parse of them.
var (
	globalTemplatesOnce sync.Once
	globalTemplatesErr  error
)

func ensureGlobalTemplates(t *testing.T) {
	t.Helper()
	globalTemplatesOnce.Do(func() {
		globalTemplatesErr = parseEmbeddedTemplates()
	})
	if globalTemplatesErr != nil {
		t.Fatal(globalTemplatesErr)
	}
}

func TestLanguageFromHeader(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"", DefaultLanguage},
		{"   ", DefaultLanguage},
		{"fr", "fr"},
		{"fr-FR,fr;q=0.9,en;q=0.8", "fr"},
		{"en-GB,en;q=0.9", "en"},
		{"de-AT,de;q=0.9", "de"},
		{"zh-CN,zh;q=0.9,en;q=0.7", "zh"},
		{"zh-Hant-TW", "zh"},
		{"ar", "ar"},
		{"es-MX,es;q=0.9", "es"},
		{"pt-BR,pt;q=0.9", "pt"},
		{"it-IT,it;q=0.9", "it"},
		{"ru-RU,ru;q=0.9", "ru"},
		{"de,en;q=0.8", "de"},
		{"en;q=0,fr;q=0.5", "fr"},
		{"nl-BR,nl;q=0.9", DefaultLanguage},
		{"!!!", DefaultLanguage},
		{"fr;q=abc", DefaultLanguage},
	}

	for _, tc := range cases {
		if got := LanguageFromHeader(tc.header); got != tc.want {
			t.Errorf("LanguageFromHeader(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestLanguageDir(t *testing.T) {
	if got := LanguageDir("ar"); got != "rtl" {
		t.Errorf("LanguageDir(ar) = %q, want rtl", got)
	}

	for _, lang := range []string{"en", "fr", "de", "zz"} {
		if got := LanguageDir(lang); got != "ltr" {
			t.Errorf("LanguageDir(%q) = %q, want ltr", lang, got)
		}
	}
}

func TestTranslator(t *testing.T) {
	fr := NewTranslator("fr")
	if fr.Lang != "fr" {
		t.Errorf("Lang = %q, want fr", fr.Lang)
	}

	if got := fr.Tr("nav.home"); got != "accueil" {
		t.Errorf(`Tr("nav.home") = %q, want "accueil"`, got)
	}

	if got := fr.Tr("nonexistent.key"); got != "nonexistent.key" {
		t.Errorf("Tr of unknown key = %q, want the key itself", got)
	}

	if got := fr.TF("index.feature_max_upload", "10 GB"); got != "Envoyez jusqu'à 10 GB" {
		t.Errorf("TF = %q, want %q", got, "Envoyez jusqu'à 10 GB")
	}

	// Unsupported languages fall back to the default language.
	nl := NewTranslator("nl")
	if nl.Lang != DefaultLanguage {
		t.Errorf("Lang = %q, want %q", nl.Lang, DefaultLanguage)
	}

	if got := nl.Tr("nav.home"); got != "home" {
		t.Errorf("Tr = %q, want %q", got, "home")
	}
}

// TestCatalogsMatchDefaultLanguage keeps every catalog in sync with the
// default language one: same keys, no extras, no missing entries.
func TestCatalogsMatchDefaultLanguage(t *testing.T) {
	en := catalogs[DefaultLanguage]

	for _, lang := range supportedLanguages {
		messages, ok := catalogs[lang]
		if !ok {
			t.Fatalf("missing catalog for %q", lang)
		}

		for key := range en {
			if _, ok := messages[key]; !ok {
				t.Errorf("catalog %q is missing key %q", lang, key)
			}
		}

		for key := range messages {
			if _, ok := en[key]; !ok {
				t.Errorf("catalog %q has key %q missing from %q", lang, key, DefaultLanguage)
			}
		}
	}
}

// TestTemplateKeysExistInCatalog catches translation keys used by the
// templates but missing from the catalogs.
func TestTemplateKeysExistInCatalog(t *testing.T) {
	keyRe := regexp.MustCompile(`\{\{\s*\.T\.T[rF]? "([^"]+)"`)

	entries, err := fs.ReadDir(webFS, "web")
	if err != nil {
		t.Fatal(err)
	}

	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (!strings.HasSuffix(name, ".html") && !strings.HasSuffix(name, ".txt")) {
			continue
		}

		data, err := fs.ReadFile(webFS, "web/"+name)
		if err != nil {
			t.Fatal(err)
		}

		for _, match := range keyRe.FindAllSubmatch(data, -1) {
			key := string(match[1])
			if _, ok := catalogs[DefaultLanguage][key]; !ok {
				t.Errorf("%s: translation key %q missing from %q catalog", name, key, DefaultLanguage)
			}
			checked++
		}
	}

	if checked == 0 {
		t.Fatal("no translation keys found in the embedded templates")
	}
}

type indexData struct {
	Hostname      string
	WebAddress    string
	EmailContact  string
	GAKey         string
	UserVoiceKey  string
	PurgeTime     string
	MaxUploadSize string
	SampleToken   string
	SampleToken2  string
	Lang          string
	Dir           string
	T             Translator
}

// newIndexSet builds a fresh template set with the embedded templates
// loaded. Tests use their own set because html/template refuses to parse
// into a set that has already executed.
func newIndexSet(t *testing.T, before func(*htmlTemplate.Template)) *htmlTemplate.Template {
	t.Helper()

	html := initHTMLTemplates()
	text := initTextTemplates()

	if before != nil {
		before(html)
	}

	if err := parseEmbeddedTemplatesInto(html, text); err != nil {
		t.Fatal(err)
	}

	return html
}

func renderIndex(t *testing.T, lang string) string {
	t.Helper()

	html := newIndexSet(t, nil)

	tr := NewTranslator(lang)
	data := indexData{
		Hostname:     "localhost",
		WebAddress:   "http://localhost:8080/",
		SampleToken:  "aaaaaaa",
		SampleToken2: "bbbbbbb",
		Lang:         tr.Lang,
		Dir:          tr.Dir,
		T:            tr,
	}

	var buf bytes.Buffer
	if err := html.ExecuteTemplate(&buf, "index.html", data); err != nil {
		t.Fatal(err)
	}

	return buf.String()
}

func TestIndexTemplateLocalized(t *testing.T) {
	body := renderIndex(t, "fr")

	for _, want := range []string{
		`lang="fr"`,
		"Partage de fichiers facile en ligne de commande",
		"accueil",
		"en savoir plus",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("French index page missing %q", want)
		}
	}

	if strings.Contains(body, "Easy file sharing from the command line") {
		t.Error("English text leaked into the French index page")
	}
}

func TestIndexTemplateNewLanguages(t *testing.T) {
	cases := map[string]string{
		"pt": "Compartilhamento de arquivos fácil pela linha de comando",
		"it": "Condivisione di file facile dalla riga di comando",
		"ru": "Простой обмен файлами через командную строку",
	}

	for lang, want := range cases {
		body := renderIndex(t, lang)
		if !strings.Contains(body, want) {
			t.Errorf("%s index page missing %q", lang, want)
		}
		if !strings.Contains(body, `lang="`+lang+`"`) {
			t.Errorf("%s index page missing lang attribute", lang)
		}
	}
}

func TestIndexTemplateDefaultLanguage(t *testing.T) {
	body := renderIndex(t, "nl") // unsupported, must fall back to English

	if !strings.Contains(body, `lang="en"`) {
		t.Error(`index page missing lang="en"`)
	}

	if !strings.Contains(body, "Easy file sharing from the command line") {
		t.Error("English index page missing its hero title")
	}
}

func TestIndexTemplateArabicIsRTL(t *testing.T) {
	body := renderIndex(t, "ar")

	if !strings.Contains(body, `lang="ar"`) || !strings.Contains(body, `dir="rtl"`) {
		t.Error("Arabic index page missing lang/dir attributes")
	}
}

// TestEmbeddedTemplatesOverrideModuleTemplates verifies that the localized
// templates shipped with this repository replace the same-name templates
// coming from the transfer.sh-web module.
func TestEmbeddedTemplatesOverrideModuleTemplates(t *testing.T) {
	// Simulate the module copies being parsed first.
	marker := func(html *htmlTemplate.Template) {
		if _, err := html.New("index.html").Parse(`OVERRIDE-MARKER {{.T.Tr "index.hero_title"}}`); err != nil {
			t.Fatal(err)
		}
	}

	html := newIndexSet(t, marker)

	tr := NewTranslator("de")
	data := indexData{Hostname: "localhost", Lang: tr.Lang, Dir: tr.Dir, T: tr}

	var buf bytes.Buffer
	if err := html.ExecuteTemplate(&buf, "index.html", data); err != nil {
		t.Fatal(err)
	}
	body := buf.String()

	if strings.Contains(body, "OVERRIDE-MARKER") {
		t.Error("the embedded template did not override the module template")
	}

	if !strings.Contains(body, "Einfaches Teilen von Dateien über die Kommandozeile") {
		t.Error("German index page missing its hero title")
	}
}

func TestViewHandlerLocalized(t *testing.T) {
	ensureGlobalTemplates(t)

	srvr := &Server{proxyPort: "8080", randomTokenLength: 8}

	// HTML branch, French.
	req := httptest.NewRequest("GET", "http://example.com/", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Accept-Language", "fr-FR,fr;q=0.9")

	w := httptest.NewRecorder()
	srvr.viewHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	body := w.Body.String()
	if !strings.Contains(body, "Partage de fichiers facile en ligne de commande") {
		t.Error("French index page missing its hero title")
	}

	if vary := w.Header().Get("Vary"); !strings.Contains(vary, "Accept-Language") {
		t.Errorf("Vary = %q, want it to mention Accept-Language", vary)
	}

	// Text branch, German.
	req = httptest.NewRequest("GET", "http://example.com/", nil)
	req.Header.Set("Accept", "text/plain")
	req.Header.Set("Accept-Language", "de")

	w = httptest.NewRecorder()
	srvr.viewHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	if body := w.Body.String(); !strings.Contains(body, "gemacht mit <3 von DutchCoders") {
		t.Error("German text index missing its footer line")
	}
}

func TestLanguageFromRequestQuery(t *testing.T) {
	req := httptest.NewRequest("GET", "http://example.com/?lang=fr", nil)
	req.Header.Set("Accept-Language", "en")
	if got := LanguageFromRequest(req); got != "fr" {
		t.Errorf("LanguageFromRequest = %q, want fr (query should win over Accept-Language)", got)
	}
}

func TestLanguageFromRequestCookie(t *testing.T) {
	req := httptest.NewRequest("GET", "http://example.com/", nil)
	req.Header.Set("Accept-Language", "en")
	req.AddCookie(&http.Cookie{Name: langCookieName, Value: "de"})
	if got := LanguageFromRequest(req); got != "de" {
		t.Errorf("LanguageFromRequest = %q, want de (cookie should win over Accept-Language)", got)
	}
}

func TestLanguagePrecedence(t *testing.T) {
	req := httptest.NewRequest("GET", "http://example.com/?lang=zh", nil)
	req.Header.Set("Accept-Language", "en")
	req.AddCookie(&http.Cookie{Name: langCookieName, Value: "de"})
	if got := LanguageFromRequest(req); got != "zh" {
		t.Errorf("LanguageFromRequest = %q, want zh (query should win over cookie)", got)
	}
}

func TestUnsupportedLangFallsBack(t *testing.T) {
	// An unsupported ?lang value is ignored; fall back to Accept-Language.
	req := httptest.NewRequest("GET", "http://example.com/?lang=xyz", nil)
	req.Header.Set("Accept-Language", "fr")
	if got := LanguageFromRequest(req); got != "fr" {
		t.Errorf("LanguageFromRequest = %q, want fr", got)
	}

	// An unsupported cookie value is ignored too.
	req = httptest.NewRequest("GET", "http://example.com/", nil)
	req.Header.Set("Accept-Language", "de")
	req.AddCookie(&http.Cookie{Name: langCookieName, Value: "xyz"})
	if got := LanguageFromRequest(req); got != "de" {
		t.Errorf("LanguageFromRequest = %q, want de", got)
	}
}

func TestViewHandlerSetsLanguageCookie(t *testing.T) {
	ensureGlobalTemplates(t)

	srvr := &Server{proxyPort: "8080", randomTokenLength: 8}

	req := httptest.NewRequest("GET", "http://example.com/?lang=es", nil)
	req.Header.Set("Accept", "text/html")

	w := httptest.NewRecorder()
	srvr.viewHandler(w, req)

	resp := w.Result()
	defer resp.Body.Close()

	found := false
	for _, c := range resp.Cookies() {
		if c.Name == langCookieName && c.Value == "es" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a %q cookie to remember the explicit choice, got %v", langCookieName, resp.Cookies())
	}
}

func TestFlagBarRendered(t *testing.T) {
	body := renderIndex(t, "fr")

	if !strings.Contains(body, `class="lang-switcher"`) {
		t.Error("index page missing the language switcher")
	}

	for _, code := range supportedLanguages {
		if !strings.Contains(body, "?lang="+code) {
			t.Errorf("index page missing flag link for %q", code)
		}
	}

	// The current language's flag is marked active, the others are not.
	if !strings.Contains(body, `aria-label="Français" class="active"`) {
		t.Error("French flag not marked active on a French page")
	}
	if strings.Contains(body, `aria-label="English" class="active"`) {
		t.Error("English flag should not be active on a French page")
	}
}

func TestScriptsMainHandlerLocalized(t *testing.T) {
	get := func(lang string) string {
		req := httptest.NewRequest("GET", "/scripts/main.js", nil)
		if lang != "" {
			req.Header.Set("Accept-Language", lang)
		}
		w := httptest.NewRecorder()
		scriptsMainHandler(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/javascript") {
			t.Errorf("Content-Type = %q, want application/javascript", ct)
		}
		return w.Body.String()
	}

	fr := get("fr")
	if !strings.Contains(fr, "# Jeton de suppression") {
		t.Error("French main.js missing translated deletion-token label")
	}
	if strings.Contains(fr, "# Deletion token") {
		t.Error("English deletion-token label leaked into French main.js")
	}

	en := get("")
	if !strings.Contains(en, "# Deletion token") {
		t.Error("default main.js missing the English deletion-token label")
	}
}
