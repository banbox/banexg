package binance

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
)

func getBinance(param map[string]interface{}) *Binance {
	log.Setup("info", "")
	args := utils.SafeParams(param)
	local := make(map[string]interface{})
	err_ := utils.ReadJsonFile("local.json", &local, utils.JsonNumAuto)
	if err_ != nil && !errors.Is(err_, fs.ErrNotExist) { // without credentials, offline tests still run
		panic(err_)
	}
	for k, v := range local {
		args[k] = v
	}
	exg, err := New(args)
	if err != nil {
		panic(err)
	}
	return exg
}

// needLocal skips a test that talks to the real venue unless local.json (credentials) is present.
func needLocal(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("local.json"); err != nil {
		t.Skip("needs local.json and network access")
	}
}
