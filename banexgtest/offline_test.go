package banexgtest_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

func TestOfflineGuard(t *testing.T) {
	if os.Getenv("BANEXG_LIVE") == "1" || os.Getenv("OKX_LIVE") == "1" {
		t.Skip("the guard is off for live tests")
	}
	if how := os.Getenv("BANEXG_GUARD_PROBE"); how != "" {
		defer func() { _ = recover() }() // must not save the test
		switch how {
		case "http":
			_, _ = http.Get("http://venue.invalid/private")
		case "init":
			exg := &banexg.Exchange{ExgInfo: &banexg.ExgInfo{}, Options: map[string]interface{}{}}
			if err := exg.Init(); err != nil {
				t.Fatal(err)
			}
			_, _ = exg.HttpClient.Get("https://venue.invalid/private")
		case "dial":
			_, _ = net.Dial("tcp", "venue.invalid:443")
		}
		return
	}
	for how, want := range map[string]string{
		"http": "GET http://venue.invalid/private",
		"init": "GET https://venue.invalid/private",
		"dial": "DNS lookup of venue.invalid",
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOfflineGuard$")
		cmd.Env = append(os.Environ(), "BANEXG_GUARD_PROBE="+how)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), want) || !strings.Contains(string(out), "TestOfflineGuard(") {
			t.Errorf("%s: err=%v, want a crash naming %q and the test:\n%s", how, err, want, out)
		}
	}
}

// The guard works only in test binaries that import banexgtest.
func TestEveryTestDirIsHermetic(t *testing.T) {
	has := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		has[dir] = has[dir] || dir == filepath.Join("..", "banexgtest")
		for _, imp := range f.Imports {
			has[dir] = has[dir] || imp.Path.Value == `"github.com/banbox/banexg/banexgtest"`
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, ok := range has {
		if !ok {
			t.Errorf(`%s: add a hermetic_test.go importing _ "github.com/banbox/banexg/banexgtest"`, dir)
		}
	}
}
