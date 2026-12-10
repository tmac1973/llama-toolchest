package forks

import "strings"

// draftVocabNames are Avalon's AVALON_DRAFT_VOCAB values, in the
// installer's order.
const draftVocabChoices = "auto, en-fr, cjk, latin, fr, cyrillic, arabic, en, full"

// DraftVocabChoices is the AVALON_DRAFT_VOCAB values, for an error.
func DraftVocabChoices() string { return draftVocabChoices }

// ResolveDraftVocab interprets AVALON_DRAFT_VOCAB in environ (a later
// line for the same name wins). An empty value is auto. raw is the
// value used. list is the draft-vocab file stem when a list is needed.
// full means the draft uses the whole vocabulary. ok is false when raw
// is not one of DraftVocabChoices.
func ResolveDraftVocab(environ []string) (raw, list string, full, ok bool) {
	raw = strings.TrimSpace(envValue(environ, "AVALON_DRAFT_VOCAB"))
	if raw == "" {
		raw = "auto"
	}
	switch raw {
	case "full":
		return raw, "", true, true
	case "auto":
		return raw, draftVocabAuto(environ), false, true
	case "en-fr", "cjk", "latin", "fr", "cyrillic", "arabic", "en":
		return raw, raw, false, true
	default:
		return raw, "", false, false
	}
}

// envValue returns the last NAME=value for name. A later line replaces
// an earlier one, as Env does.
func envValue(lines []string, name string) string {
	var v string
	for _, line := range lines {
		n, value, ok := strings.Cut(line, "=")
		if ok && n == name {
			v = value
		}
	}
	return v
}

// draftVocabAuto is Avalon's draft_vocab_auto: any Chinese, Japanese or
// Korean locale keeps cjk; otherwise the first other script's list;
// otherwise en-fr. English, French, and no locale are en-fr.
func draftVocabAuto(environ []string) string {
	get := func(name string) string { return envValue(environ, name) }
	var tags []string
	for _, part := range strings.FieldsFunc(get("LANGUAGE"), func(r rune) bool {
		return r == ':' || r == ' ' || r == '\t'
	}) {
		tags = append(tags, part)
	}
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LC_CTYPE", "LC_TIME", "LC_NUMERIC", "LC_MONETARY"} {
		if v := get(name); v != "" {
			tags = append(tags, v)
		}
	}
	first := ""
	for _, tag := range tags {
		s := draftVocabScript(tag)
		if s == "cjk" {
			return "cjk"
		}
		if first == "" {
			first = s
		}
	}
	if first == "" {
		return "en-fr"
	}
	return first
}

// draftVocabScript is Avalon's draft_vocab_script: one locale or
// language tag becomes cjk, cyrillic, arabic, en-fr, latin, or nothing.
func draftVocabScript(tag string) string {
	t := strings.ToLower(tag)
	switch t {
	case "", "c", "posix":
		return ""
	}
	if strings.HasPrefix(t, "c.") || strings.HasPrefix(t, "posix.") {
		return ""
	}
	var modifier string
	if i := strings.IndexByte(t, '@'); i >= 0 {
		modifier = t[i+1:]
		t = t[:i]
	}
	if i := strings.IndexByte(t, '.'); i >= 0 {
		t = t[:i]
	}
	t = strings.ReplaceAll(t, "_", "-")
	lang, rest, _ := strings.Cut(t, "-")
	script := "-" + rest + "-"
	if lang == "fr" {
		return "en-fr"
	}
	for _, s := range []string{"hans", "hant", "hani", "jpan", "kore", "hang", "hira", "kana", "bopo"} {
		if strings.Contains(script, "-"+s+"-") {
			return "cjk"
		}
	}
	if containsWord("zh ja ko yue cmn wuu hak nan gan lzh", lang) {
		return "cjk"
	}
	switch {
	case strings.Contains(script, "-cyrl-") || modifier == "cyrillic":
		return "cyrillic"
	case strings.Contains(script, "-arab-") || modifier == "arabic":
		return "arabic"
	case (strings.Contains(script, "-latn-") || modifier == "latin") && lang != "en":
		return "latin"
	}
	if containsWord("ru uk be bg mk sr kk ky tg mn tt ba cv ce os sah ab av kv udm", lang) {
		return "cyrillic"
	}
	if containsWord("ar fa ur ps sd ckb ug prs", lang) {
		return "arabic"
	}
	if containsWord("de fr es pt it nl pl cs sk sl hr bs ro hu sv da nb nn no fi et lv lt tr vi id ms ca gl eu af sq is ga cy mt fil tl sw lb fo gd br oc rm eo la uz az tk hsb dsb ast an co fy sc se smn nds wa ln zu xh st tn yo ig ha so mg haw mi sm to", lang) {
		return "latin"
	}
	return ""
}

func containsWord(list, word string) bool {
	return word != "" && strings.Contains(" "+list+" ", " "+word+" ")
}
