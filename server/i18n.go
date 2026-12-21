package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

// DefaultLanguage is the language used when the client does not ask for a
// language the web UI is translated into.
const DefaultLanguage = "en"

// supportedLanguages lists the languages the web UI is translated into.
var supportedLanguages = []string{"en", "fr", "es", "de", "zh", "ar", "pt", "it", "ru"}

// rtlLanguages are written right-to-left and get dir="rtl" on the document.
var rtlLanguages = map[string]bool{"ar": true}

// catalogs maps a language code to its message catalog. It is loaded once at
// startup from the embedded web/i18n/*.json files.
var catalogs map[string]map[string]string

func init() {
	catalogs = map[string]map[string]string{}

	entries, err := fs.ReadDir(webFS, "web/i18n")
	if err != nil {
		panic(fmt.Sprintf("i18n: reading embedded catalogs: %v", err))
	}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}

		data, err := fs.ReadFile(webFS, "web/i18n/"+name)
		if err != nil {
			panic(fmt.Sprintf("i18n: reading catalog %s: %v", name, err))
		}

		var messages map[string]string
		if err := json.Unmarshal(data, &messages); err != nil {
			panic(fmt.Sprintf("i18n: parsing catalog %s: %v", name, err))
		}

		catalogs[strings.TrimSuffix(name, ".json")] = messages
	}

	if _, ok := catalogs[DefaultLanguage]; !ok {
		panic("i18n: missing default language catalog " + DefaultLanguage)
	}
}

// Translator renders message keys for one language. It is handed to the web
// templates as their .T and .TF fields.
type Translator struct {
	Lang     string
	Dir      string
	messages map[string]string
}

// NewTranslator returns a Translator for lang. Unknown languages fall back
// to DefaultLanguage.
func NewTranslator(lang string) Translator {
	if _, ok := catalogs[lang]; !ok {
		lang = DefaultLanguage
	}

	return Translator{
		Lang:     lang,
		Dir:      LanguageDir(lang),
		messages: catalogs[lang],
	}
}

// LanguageDir returns the writing direction for lang: "rtl" or "ltr".
func LanguageDir(lang string) string {
	if rtlLanguages[lang] {
		return "rtl"
	}

	return "ltr"
}

// Tr returns the translation of key for this Translator's language. Keys
// missing from the catalog fall back to the default language and then to the
// key itself, so a missing translation degrades gracefully instead of
// rendering an empty string.
func (t Translator) Tr(key string) string {
	if msg, ok := t.messages[key]; ok && msg != "" {
		return msg
	}

	if msg, ok := catalogs[DefaultLanguage][key]; ok && msg != "" {
		return msg
	}

	return key
}

// TF is Tr with fmt.Sprintf applied to the translation, for messages that
// embed dynamic values such as the maximum upload size.
func (t Translator) TF(key string, args ...any) string {
	msg := t.Tr(key)
	if len(args) == 0 {
		return msg
	}

	return fmt.Sprintf(msg, args...)
}

// langCookieName is the cookie used to remember an explicit language choice
// made through the ?lang= query parameter (the language switcher flags).
const langCookieName = "lang"

// isSupportedLanguage reports whether lang is one of the languages the web
// UI is translated into.
func isSupportedLanguage(lang string) bool {
	return slices.Contains(supportedLanguages, lang)
}

// LanguageFromRequest resolves the language for a request. Precedence: an
// explicit ?lang= query parameter, then a remembered lang cookie, then the
// Accept-Language header, then the default language.
func LanguageFromRequest(r *http.Request) string {
	lang, _ := languageChoice(r)
	return lang
}

// languageChoice resolves the language for a request and reports whether it
// came from an explicit ?lang= parameter, in which case callers should
// remember it by setting the lang cookie so the choice survives navigation.
func languageChoice(r *http.Request) (string, bool) {
	if q := r.URL.Query().Get("lang"); isSupportedLanguage(q) {
		return q, true
	}

	if c, err := r.Cookie(langCookieName); err == nil && isSupportedLanguage(c.Value) {
		return c.Value, false
	}

	return LanguageFromHeader(r.Header.Get("Accept-Language")), false
}

// setLanguageCookie remembers an explicit language choice for a year.
func setLanguageCookie(w http.ResponseWriter, lang string) {
	http.SetCookie(w, &http.Cookie{
		Name:   langCookieName,
		Value:  lang,
		Path:   "/",
		MaxAge: 60 * 60 * 24 * 365,
	})
}

// LanguageFromHeader picks the first supported language offered in an
// Accept-Language header, honoring quality weights, and returns
// DefaultLanguage when the header is empty, malformed, or offers no
// supported language.
func LanguageFromHeader(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return DefaultLanguage
	}

	tags, _, err := language.ParseAcceptLanguage(header)
	if err != nil {
		return DefaultLanguage
	}

	for _, tag := range tags {
		base, conf := tag.Base()
		if conf == language.No {
			continue
		}

		code := base.String()
		if slices.Contains(supportedLanguages, code) {
			return code
		}
	}

	return DefaultLanguage
}
