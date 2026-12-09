package tradovate

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/banbox/banexg/errs"
)

// The sockets speak a SockJS derived text protocol. Server frames: "o" (open), "h" (heartbeat), "a[<json>,...]"
// (responses and events) and "c[<code>,<reason>]" (close). Client frames: a request is four lines
// "endpoint\nid\nquery\nbody" and the heartbeat is "[]", sent about every 2.5 seconds.

const heartbeatFrame = "[]"

// encodeReq builds a client request. endpoint and query must not contain line breaks.
func encodeReq(endpoint string, id int64, query, body string) (string, *errs.Error) {
	if strings.ContainsAny(endpoint, "\r\n") || strings.ContainsAny(query, "\r\n") {
		return "", errs.NewMsg(errs.CodeParamInvalid, "endpoint and query must not contain line breaks")
	}
	return fmt.Sprintf("%s\n%d\n%s\n%s", endpoint, id, query, body), nil
}

// parseFrame splits a server frame: its kind byte, the messages of an "a" frame and the payload of a "c" frame.
func parseFrame(data []byte) (byte, []*msg, string, *errs.Error) {
	if len(data) == 0 {
		return 0, nil, "", errs.NewMsg(errs.CodeWsInvalidMsg, "empty frame")
	}
	switch kind := data[0]; kind {
	case 'o', 'h':
		return kind, nil, "", nil
	case 'c':
		return kind, nil, string(data[1:]), nil
	case 'a':
		var msgs []*msg
		if err := json.Unmarshal(data[1:], &msgs); err != nil {
			return kind, nil, "", errs.New(errs.CodeWsInvalidMsg, err)
		}
		return kind, msgs, "", nil
	default:
		return kind, nil, "", errs.NewMsg(errs.CodeWsInvalidMsg, "unknown frame kind %q", kind)
	}
}
