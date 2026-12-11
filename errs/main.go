package errs

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

func NewFull(code int, err error, format string, a ...any) *Error {
	msg := fmt.Sprintf(format, a...)
	var res *Error
	if errors.As(err, &res) {
		res.msg = fmt.Sprintf("%s %s", res.msg, msg)
		return res
	}
	return &Error{Code: code, err: err, msg: msg, Stack: CallStack(3, 30)}
}

func NewMsg(code int, format string, a ...any) *Error {
	return &Error{Code: code, msg: fmt.Sprintf(format, a...), Stack: CallStack(3, 30)}
}

// NewMsgNoStack is NewMsg without the call stack: for expected, frequent rejections (invalid request fields)
// whose origin is evident from the message, where capturing and formatting the stack costs more than the caller's
// own work.
func NewMsgNoStack(code int, format string, a ...any) *Error {
	return &Error{Code: code, msg: fmt.Sprintf(format, a...)}
}

func New(code int, err error) *Error {
	var res *Error
	if errors.As(err, &res) {
		return res
	}
	return &Error{Code: code, err: err, Stack: CallStack(3, 30)}
}

func (e *Error) Short() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("[%s] %s", e.CodeName(), e.Message())
}

func (e *Error) CodeName() string {
	codeNameLock.Lock()
	name, ok := errCodeNames[e.Code]
	codeNameLock.Unlock()
	if ok {
		return name
	}
	return strconv.Itoa(e.Code)
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("[%s] %s\n%s", e.CodeName(), e.Message(), e.Stack)
}

func (e *Error) Message() string {
	if e.err == nil {
		return e.msg
	}
	var errMsg string
	if PrintErr != nil {
		errMsg = PrintErr(e.err)
	} else {
		errMsg = e.err.Error()
	}
	if e.msg == "" {
		return errMsg
	}
	return fmt.Sprintf("%s %s", e.msg, errMsg)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func CallStack(skip, maxNum int) string {
	pc := make([]uintptr, maxNum)
	n := runtime.Callers(skip, pc)
	frames := runtime.CallersFrames(pc[:n])
	var texts = make([]string, 0, 16)
	for {
		f, more := frames.Next()
		texts = append(texts, fmt.Sprintf("  at %v:%v %v", f.File, f.Line, f.Function))
		if !more {
			break
		}
	}
	return strings.Join(texts, "\n")
}

func UpdateErrNames(data map[int]string) {
	codeNameLock.Lock()
	for k, v := range data {
		errCodeNames[k] = v
	}
	codeNameLock.Unlock()
}
