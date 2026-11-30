package log

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestDefaultEncoderDisplaysHostOffsetForUTCInstants(t *testing.T) {
	stamp := time.Date(2026, 11, 29, 18, 42, 48, 0, time.UTC)
	want := stamp.In(time.Local).Format("2006/01/02 15:04:05.000 -07:00")
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			encoder := NewTextEncoderByConfig(&Config{Format: format})
			output, err := encoder.EncodeEntry(zapcore.Entry{Time: stamp, Message: "load markets"}, []zap.Field{zap.Time("barEnd", stamp)})
			if err != nil {
				t.Fatal(err)
			}
			defer output.Free()
			if strings.Count(output.String(), want) != 2 {
				t.Fatalf("want entry and field in host timezone (%s), got %s", want, output.String())
			}
		})
	}
}

func TestDisplayTimezoneForExistingAndScopedLogger(t *testing.T) {
	t.Cleanup(func() { SetDisplayLocation(nil) })
	var global, scoped bytes.Buffer
	logger, _, err := InitLoggerWithWriteSyncer(&Config{Level: "info"}, zapcore.AddSync(&global), nil)
	if err != nil {
		t.Fatal(err)
	}
	fixed, _, err := InitLoggerWithWriteSyncer(&Config{
		Level: "info", DisplayLocation: time.FixedZone("scoped", -5*3600),
	}, zapcore.AddSync(&scoped), nil)
	if err != nil {
		t.Fatal(err)
	}
	SetDisplayLocation(time.FixedZone("process", 8*3600))
	stamp := time.Date(2026, 11, 29, 18, 42, 48, 0, time.UTC)
	logger.Info("load markets", zap.Time("barEnd", stamp))
	fixed.Info("load markets", zap.Time("barEnd", stamp))
	if !strings.Contains(global.String(), "2026/11/30 02:42:48.000 +08:00") {
		t.Fatalf("global logger: %s", &global)
	}
	if !strings.Contains(scoped.String(), "2026/11/29 13:42:48.000 -05:00") {
		t.Fatalf("scoped logger: %s", &scoped)
	}
}
