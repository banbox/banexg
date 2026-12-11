package utils

import (
	"fmt"
	"math"
	"testing"

	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

func TestSonicUnmarshal(t *testing.T) {
	// sonic默认反序列化json中的number时，使用float64，对于一些大的int64的值，会导致精度损失，这里是测试哪些类型会有精度损失
	// 使用utils.UnmarshalString替换后，大整数都能正常解析了
	runSonicItem("MaxInt64", math.MaxInt64)
	runSonicItem("MinInt64", math.MinInt64)
	runSonicItem("MaxInt32", math.MaxInt32)
	runSonicItem("MinInt32", math.MinInt32)
	runSonicItem("MaxFloat64", math.MaxFloat64)
	runSonicItem("MaxFloat32", math.MaxFloat32)
}

func runSonicItem[T comparable](name string, val T) {
	text, err := MarshalString(val)
	if err != nil {
		panic(fmt.Sprintf("marshal %v fail: %v", name, err))
	}
	textWrap := fmt.Sprintf("{\"val\":%v}", text)
	var res = make(map[string]interface{})
	// err2 := UnmarshalString(textWrap, &res)
	err2 := UnmarshalString(textWrap, &res, JsonNumAuto)
	if err2 != nil {
		log.Error("unmarshal fail", zap.String("name", name), zap.Error(err2))
	}
	input := fmt.Sprintf("%v", val)
	output := fmt.Sprintf("%v", res["val"])
	if input != output {
		log.Error("unmarshal wrong", zap.String("name", name), zap.String("input", input),
			zap.String("text", text), zap.String("output", output))
	}
}

func TestGetSystemProxy(t *testing.T) {
	prx, err := GetSystemProxy()
	if err != nil {
		t.Fatalf("GetSystemProxy: %v", err)
	}
	if prx != nil && (prx.Host == "" || prx.Port == "" || prx.Protocol == "") { // nil: no system proxy is set
		t.Fatalf("incomplete proxy: %+v", prx)
	}
}

func TestParseScutilProxy(t *testing.T) {
	on := "<dictionary> {\n  HTTPEnable : 1\n  HTTPPort : 7890\n  HTTPProxy : 127.0.0.1\n  HTTPSEnable : 0\n}\n"
	if p := parseScutilProxy(on); p == nil || p.Host != "127.0.0.1" || p.Port != "7890" || p.Protocol != "http" {
		t.Fatalf("enabled proxy: %+v", p)
	}
	for _, off := range []string{"<dictionary> {\n  HTTPEnable : 0\n  HTTPPort : 7890\n  HTTPProxy : 127.0.0.1\n}\n",
		"<dictionary> {\n  HTTPEnable : 1\n}\n", ""} {
		if p := parseScutilProxy(off); p != nil {
			t.Fatalf("%q: want no proxy, got %+v", off, p)
		}
	}
}
