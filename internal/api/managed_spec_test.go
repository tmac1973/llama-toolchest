package api

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

var updateSpecs = flag.Bool("update-specs", false, "rewrite the saved container specifications")

// The container of a Basalt instance is the one that toolchest made before
// the engines shared code (#1046): the files under testdata/managed were
// written then. A change of one of them changes the containers of users.
func TestSavedContainerSpecs(t *testing.T) {
	for _, install := range []string{"container", "host"} {
		t.Run(install, func(t *testing.T) {
			r := newBasaltRig(t)
			port := 0
			if install == "host" {
				r.inContainerFn = func() bool { return false }
				r.eng.SelfOK = false
				port = freePorts(t, 1)
				r.cfg.GenPortStart, r.cfg.GenPortCount = port, 1
			}
			r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
			r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
			r.wait(t, "main", process.StateRunning)
			spec, ok := r.eng.Spec(basalt.ContainerName("main"))
			if !ok {
				t.Fatal("there is no container")
			}
			data, err := json.MarshalIndent(spec, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			// What differs from one machine or run to the next.
			var replace []string
			if install == "host" {
				replace = append(replace, fmt.Sprintf(`"HostPort": %d`, port), `"HostPort": 1`)
				if os.Getuid() != 0 {
					replace = append(replace, fmt.Sprintf(`"User": "%d:%d"`, os.Getuid(), os.Getgid()), `"User": "1000:1000"`)
				}
			}
			replace = append(replace, r.cfg.DataDir, "/DATA")
			got := strings.NewReplacer(replace...).Replace(string(data)) + "\n"

			path := filepath.Join("testdata", "managed", "basalt-"+install+".json")
			if *updateSpecs {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("the container changed:\n%s\nwant\n%s", got, want)
			}
		})
	}
}
