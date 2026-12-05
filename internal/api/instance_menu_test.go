package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// menuOf returns the ⋯ menu of the row of instance id, and the part of
// the row's action cell before it (the primary button).
func menuOf(t *testing.T, body, engine, id string) (primary, menu string) {
	t.Helper()
	row := `data-engine="` + engine + `" data-instance-id="` + id + `"`
	i := strings.Index(body, row)
	if i < 0 {
		t.Fatalf("no %s row %s in:\n%s", engine, id, body)
	}
	rest := body[i:]
	a := strings.Index(rest, `<span class="instance-actions">`)
	m := strings.Index(rest, `<details class="dropdown instance-menu">`)
	if a < 0 || m < a {
		t.Fatalf("no actions and menu in the %s row", id)
	}
	e := strings.Index(rest[m:], `</details>`)
	return rest[a:m], rest[m : m+e]
}

func genTable(t *testing.T, s *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleGenInstances(rec, instanceReq("GET", "/", "", "", nil))
	return rec.Body.String()
}

// A running generation instance has Stop and a menu with Restart and
// Logs, but no Edit or Delete; a disabled one has Enable first.
func TestGenInstanceMenu(t *testing.T) {
	s := vramServer(t)
	runFakeInstance(t, s, "ming", "ming-image", 0, newFakeBackend(t, 0))
	addInstance(t, s, generation.Instance{ID: "off", GPU: 0, Port: 1})
	body := genTable(t, s)

	primary, menu := menuOf(t, body, "generation", "ming")
	if !strings.Contains(primary, ">Stop</button>") || strings.Contains(primary, ">Start</button>") {
		t.Errorf("running primary = %s", primary)
	}
	for _, want := range []string{`aria-label="More actions for ming"`, ">Restart</button>", `onclick="openGenLog('ming', 'ming')"`, ">Measure</button>", ">Disable</button>"} {
		if !strings.Contains(menu, want) {
			t.Errorf("running menu lacks %s", want)
		}
	}
	for _, unwanted := range []string{">Edit</button>", ">Delete</button>", ">Enable</button>"} {
		if strings.Contains(menu, unwanted) {
			t.Errorf("running menu has %s", unwanted)
		}
	}
	if !strings.Contains(body, `data-instance-id="ming" data-instance-name="ming" data-instance-running="true"`) {
		t.Error("the running row does not say it runs")
	}

	primary, menu = menuOf(t, body, "generation", "off")
	if !strings.Contains(primary, ">Enable</button>") {
		t.Errorf("disabled primary = %s", primary)
	}
	if strings.Contains(menu, ">Disable</button>") || !strings.Contains(menu, `class="menu-item danger"`) || !strings.Contains(menu, ">Edit</button>") {
		t.Errorf("disabled menu = %s", menu)
	}
}

// A stopped fork instance has Start, and Logs, Edit and Delete in its
// menu; a running one has Stop and only Logs.
func TestForkInstanceMenu(t *testing.T) {
	s, port := forkInstanceServer(t)
	s.forks.AddInstance(forks.Instance{ID: "avalon-qwen", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: port})
	primary, menu := menuOf(t, forkTable(t, s), "fork", "avalon-qwen")
	if !strings.Contains(primary, `/start?fork=avalon"`) {
		t.Errorf("stopped primary = %s", primary)
	}
	for _, want := range []string{`onclick="openForkLog(this.dataset.id)"`, ">Edit</button>", `class="menu-item danger"`} {
		if !strings.Contains(menu, want) {
			t.Errorf("stopped menu lacks %s", want)
		}
	}
}
