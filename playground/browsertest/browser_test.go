// Package browsertest drives the BUILT site (hugo output with the playground
// wasm) in headless Chrome. It needs PLAYGROUND_SITE (the public/ directory),
// CHROME and GOVCS_BROWSER_NODE_PATH (a node_modules with puppeteer-core); it
// skips when they are absent unless GOVCS_REQUIRE_BROWSER=1, which CI sets so
// the job cannot pass by skipping.
package browsertest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

type verdict struct {
	Problems []string `json:"problems"`
	Checked  int      `json:"checked"`
}

func TestPlaygroundInChrome(t *testing.T) {
	site, chrome, nodeModules := os.Getenv("PLAYGROUND_SITE"), os.Getenv("CHROME"), os.Getenv("GOVCS_BROWSER_NODE_PATH")
	if site == "" || chrome == "" || nodeModules == "" {
		if os.Getenv("GOVCS_REQUIRE_BROWSER") == "1" {
			t.Fatal("PLAYGROUND_SITE, CHROME and GOVCS_BROWSER_NODE_PATH are required")
		}
		t.Skip("PLAYGROUND_SITE, CHROME or GOVCS_BROWSER_NODE_PATH not set")
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()

	for _, width := range []int{1100, 375} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		cmd := exec.CommandContext(ctx, "node", "driver.cjs", srv.URL+"/playground/", strconv.Itoa(width))
		cmd.Env = append(os.Environ(), "NODE_PATH="+nodeModules)
		out, err := cmd.Output()
		cancel()
		if err != nil {
			t.Fatalf("width %d: node: %v\n%s", width, err, out)
		}
		var v verdict
		if err := json.Unmarshal(out, &v); err != nil {
			t.Fatalf("width %d: bad driver output %q: %v", width, out, err)
		}
		if v.Checked < 20 {
			t.Errorf("width %d: only %d checks ran", width, v.Checked)
		}
		for _, p := range v.Problems {
			t.Errorf("width %d: %s", width, p)
		}
		t.Logf("width %d: %d checks", width, v.Checked)
	}
}
