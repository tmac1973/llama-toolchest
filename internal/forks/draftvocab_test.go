package forks

import "testing"

func TestResolveDraftVocab(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		raw  string
		list string
		full bool
		ok   bool
	}{
		{name: "unset", raw: "auto", list: "en-fr", ok: true},
		{name: "english", env: []string{"LANG=en_US.UTF-8"}, raw: "auto", list: "en-fr", ok: true},
		{name: "french", env: []string{"LANG=fr_FR.UTF-8"}, raw: "auto", list: "en-fr", ok: true},
		{name: "posix", env: []string{"LANG=C.UTF-8"}, raw: "auto", list: "en-fr", ok: true},
		{name: "german", env: []string{"LANG=de_DE.UTF-8"}, raw: "auto", list: "latin", ok: true},
		{name: "portuguese", env: []string{"LANG=pt_BR.UTF-8"}, raw: "auto", list: "latin", ok: true},
		{name: "chinese", env: []string{"LANG=zh_CN.UTF-8"}, raw: "auto", list: "cjk", ok: true},
		{name: "japanese", env: []string{"LANG=ja_JP.UTF-8"}, raw: "auto", list: "cjk", ok: true},
		{name: "hans tag", env: []string{"LANG=zh-Hans"}, raw: "auto", list: "cjk", ok: true},
		{name: "russian", env: []string{"LANG=ru_RU.UTF-8"}, raw: "auto", list: "cyrillic", ok: true},
		{name: "arabic", env: []string{"LANG=ar_EG.UTF-8"}, raw: "auto", list: "arabic", ok: true},
		{name: "serbian latin", env: []string{"LANG=sr_RS@latin"}, raw: "auto", list: "latin", ok: true},
		{name: "serbian", env: []string{"LANG=sr_RS.UTF-8"}, raw: "auto", list: "cyrillic", ok: true},
		// English is in every list, so a later German locale is the one
		// that chooses. A Chinese locale wins wherever it sits.
		{name: "english then german", env: []string{"LANGUAGE=en_US:de_DE"}, raw: "auto", list: "latin", ok: true},
		{name: "german then chinese", env: []string{"LANGUAGE=de_DE:zh_CN.UTF-8"}, raw: "auto", list: "cjk", ok: true},
		{name: "explicit en", env: []string{"LANG=zh_CN.UTF-8", "AVALON_DRAFT_VOCAB=en"}, raw: "en", list: "en", ok: true},
		{name: "full", env: []string{"AVALON_DRAFT_VOCAB=full"}, raw: "full", full: true, ok: true},
		{name: "later line wins", env: []string{"AVALON_DRAFT_VOCAB=en", "AVALON_DRAFT_VOCAB=cjk"}, raw: "cjk", list: "cjk", ok: true},
		{name: "trimmed", env: []string{"AVALON_DRAFT_VOCAB= en-fr "}, raw: "en-fr", list: "en-fr", ok: true},
		{name: "unknown", env: []string{"AVALON_DRAFT_VOCAB=english"}, raw: "english", ok: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw, list, full, ok := ResolveDraftVocab(c.env)
			if raw != c.raw || list != c.list || full != c.full || ok != c.ok {
				t.Errorf("ResolveDraftVocab = %q %q full=%v ok=%v, want %q %q full=%v ok=%v", raw, list, full, ok, c.raw, c.list, c.full, c.ok)
			}
		})
	}
}
