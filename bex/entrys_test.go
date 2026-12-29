package bex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

func getExchange(t testing.TB, name string, param map[string]interface{}) map[string]interface{} {
	args := utils.SafeParams(param)
	local := make(map[string]interface{})
	localpath := "../exchanges/" + name + "/local.json"
	if _, err := os.Stat(localpath); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("live test: needs %s with API credentials", localpath)
	}
	if err := utils.ReadJsonFile(localpath, &local, utils.JsonNumAuto); err != nil {
		t.Fatal(err)
	}
	for k, v := range local {
		args[k] = v
	}
	return args
}

func TestNewExg(t *testing.T) {
	needLocal(t)
	exgName := "binance"
	args := getExchange(t, exgName, nil)
	exg, err := NewAs[banexg.TradingVenue](exgName, args)
	if err != nil {
		panic(err)
	}
	res, err := exg.FetchOHLCV("ETH/USDT:USDT", "1d", 0, 10, nil)
	if err != nil {
		panic(err)
	}
	for _, k := range res {
		fmt.Printf("%v, %v %v %v %v %v\n", k.Time, k.Open, k.High, k.Low, k.Close, k.Volume)
	}
}

// needLocal skips a test that talks to the real venue unless local.json (credentials) is present.
func needLocal(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("../exchanges/binance/local.json"); err != nil {
		t.Skip("needs local.json and network access")
	}
}
