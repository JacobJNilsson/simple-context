// The test in this file checks the text that sctx search prints for a home with one mount up and one mount down.
// The down mount prints a "Not searched" line, a cut list prints the truncated notice, and both exit 0.
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

func TestSearchPrintsHitsAndBranchErrors(t *testing.T) {
	source := protocol.Source{URL: "https://example.org/foods", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"}
	home, getenv := mountHome(t, map[string]fakeleaf.Leaf{
		"foods": {Name: "food-leaf", Tools: []fakeleaf.Tool{
			{Name: "product", Title: "Food product by barcode", Summary: "Finds name, brand and nutrients of a packaged food.", Source: source},
			{Name: "search", Title: "Food search", Summary: "Finds foods by name words.", Source: source},
			{Name: "nutrients", Title: "Nutrients", Source: source},
		}},
		"papers": {Name: "paper-leaf", Fail: protocol.KindUnavailable},
	})
	tests := []struct {
		name   string
		args   []string
		golden string
	}{
		{name: "matching hits and the down mount", args: []string{"search", "food", "barcode"}, golden: "search.golden"},
		{name: "a limit below the hit count", args: []string{"search", "--limit", "2"}, golden: "search_truncated.golden"},
		{name: "json of one branch", args: []string{"search", "--json", "--in", "foods", "nutrients"}, golden: "search_json.golden"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(append([]string{"--home", home}, tt.args...), getenv, strings.NewReader(""), &stdout, &stderr, "1.2.3")

			if code != 0 || stderr.String() != "" {
				t.Fatalf("exit code = %d, stderr = %q, want 0 and no stderr", code, stderr.String())
			}
			want, err := os.ReadFile(filepath.Join("testdata", tt.golden))
			if err != nil {
				t.Fatal(err)
			}
			if stdout.String() != string(want) {
				t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
			}
		})
	}
}
