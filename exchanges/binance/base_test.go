package binance

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
)

func getBinance(t testing.TB, param map[string]interface{}) *Binance {
	log.Setup("info", "")
	args := utils.SafeParams(param)
	local := readLocalConfig(t, "local.json")
	for k, v := range local {
		args[k] = v
	}
	exg, err := New(args)
	if err != nil {
		panic(err)
	}
	return exg
}

// readLocalConfig reads the credentials file of the live tests, skipping the test when there is none.
func readLocalConfig(t testing.TB, path string) map[string]interface{} {
	t.Helper()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("live test: needs %s with API credentials", path)
	}
	local := make(map[string]interface{})
	if err := utils.ReadJsonFile(path, &local, utils.JsonNumAuto); err != nil {
		t.Fatal(err)
	}
	return local
}

// needLocal skips a test that talks to the real venue unless local.json (credentials) is present.
func needLocal(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("local.json"); err != nil {
		t.Skip("needs local.json and network access")
	}
}
