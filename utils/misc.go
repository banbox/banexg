package utils

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/decoder"
	"github.com/go-viper/mapstructure/v2"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

func UUID(length int) string {
	randomBits := rand.Uint64()
	text := fmt.Sprintf("%x", randomBits) // 将randomBits转化为十六进制
	if len(text) > length {
		text = text[:length]
	}
	return text
}

func ArrSum(s []float64) float64 {
	var res float64
	for _, a := range s {
		res += a
	}
	return res
}

func ArrContains[T comparable](s []T, e T) bool {
	for _, a := range s {
		if a == e {
			return true
		}
	}
	return false
}

// ParamStr formats a request parameter; floats are written as plain decimals because %v would give 1e-05,
// which exchanges reject.
func ParamStr(v interface{}) string {
	switch f := v.(type) {
	case float64:
		return strconv.FormatFloat(f, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(f), 'f', -1, 32)
	}
	return fmt.Sprint(v)
}

/*
UrlEncodeMap
将map编码为url查询字符串
escape: 是否对键和值进行编码
*/
func UrlEncodeMap(params map[string]interface{}, escape bool) string {
	// 按键排序，保证输出确定（签名串与实际发送内容需一致）
	keys := slices.Sorted(maps.Keys(params))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		valueStr := ParamStr(params[k])
		// 对键和值进行URL编码
		if escape {
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(valueStr))
		} else {
			parts = append(parts, k+"="+valueStr)
		}
	}
	// 使用'&'拼接所有的键值对
	return strings.Join(parts, "&")
}

func EncodeURIComponent(str string, safe string) string {
	escapeStr := url.QueryEscape(str)
	for _, char := range safe {
		escapeStr = strings.ReplaceAll(escapeStr, url.QueryEscape(string(char)), string(char))
	}
	return escapeStr
}

func GetMapFloat(data map[string]interface{}, key string) float64 {
	if rawVal, ok := data[key]; ok {
		if rawVal == nil {
			return 0.0
		}
		val, err := strconv.ParseFloat(rawVal.(string), 64)
		if err != nil {
			return 0.0
		}
		return val
	}
	return 0.0
}

// Coerce converts a param/option value to T: numbers of any width, json.Number and numeric strings convert into
// numeric types, "true"/"false" into bool, numbers into string, and []interface{} into slices. ok is false when val
// cannot be a T (including nil).
func Coerce[T any](val interface{}) (res T, ok bool) {
	if v, ok := val.(T); ok {
		return v, true
	}
	if val == nil {
		return res, false
	}
	var err error
	switch p := any(&res).(type) {
	case *int64:
		*p, err = ParseInt64(val)
	case *int:
		var n int64
		n, err = ParseInt64(val)
		*p = int(n)
	case *float64:
		*p, err = ParseNum(val)
	case *bool:
		var s string
		if s, ok = val.(string); !ok {
			return res, false
		}
		*p, err = strconv.ParseBool(s)
	case *string:
		switch val.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
			*p = fmt.Sprint(val) // not through float64, which corrupts 19 digit ids
		default:
			var f float64
			if f, err = ParseNum(val); err == nil {
				*p = FmtFloat(f)
			}
		}
	default:
		src, isList := val.([]interface{})
		dst := reflect.TypeOf(&res).Elem()
		if !isList || dst.Kind() != reflect.Slice {
			return res, false
		}
		out := reflect.MakeSlice(dst, len(src), len(src))
		for i, elem := range src {
			v := reflect.ValueOf(elem)
			if !v.IsValid() || !v.Type().ConvertibleTo(dst.Elem()) {
				return res, false
			}
			out.Index(i).Set(v.Convert(dst.Elem()))
		}
		return out.Interface().(T), true
	}
	if err != nil {
		var zero T
		return zero, false
	}
	return res, true
}

// GetMapVal reads a typed value, converting as Coerce does; defVal when absent or not convertible.
func GetMapVal[T any](items map[string]interface{}, key string, defVal T) T {
	val, ok := items[key]
	if !ok {
		return defVal
	}
	res, ok := Coerce[T](val)
	if !ok {
		if val != nil {
			log.Error("ignore param of wrong type", zap.String("key", key), zap.String("want", fmt.Sprintf("%T", defVal)),
				zap.String("got", fmt.Sprintf("%T", val)))
		}
		return defVal
	}
	return res
}

// StrictMapVal is GetMapVal for values that select an account or environment, or restrict trading: a value that
// cannot be a T is an error instead of the default. Absent and nil give defVal.
func StrictMapVal[T any](items map[string]interface{}, key string, defVal T) (T, *errs.Error) {
	val := items[key]
	if val == nil {
		return defVal, nil
	}
	res, ok := Coerce[T](val)
	if !ok {
		return defVal, errs.NewMsg(errs.CodeParamInvalid, "%s should be %T, got %T", key, defVal, val)
	}
	return res, nil
}

// PopMapVal is GetMapVal that also removes the key.
func PopMapVal[T any](items map[string]interface{}, key string, defVal T) T {
	res := GetMapVal(items, key, defVal)
	delete(items, key)
	return res
}

/*
SafeMapVal
从字典中读取给定键的值，并自动转换为需要的类型，如果出错则返回默认值
*/
func SafeMapVal[T any](items map[string]string, key string, defVal T) (result T, err error) {
	if text, ok := items[key]; ok {
		var err error
		valType := reflect.TypeOf(defVal)
		switch valType.Kind() {
		case reflect.Int:
			var val int
			val, err = strconv.Atoi(text)
			result = any(val).(T)
		case reflect.Int64:
			var val int64
			val, err = strconv.ParseInt(text, 10, 64)
			result = any(val).(T)
		case reflect.Float64:
			var val float64
			val, err = strconv.ParseFloat(text, 64)
			result = any(val).(T)
		case reflect.Bool:
			var val bool
			val, err = strconv.ParseBool(text)
			result = any(val).(T)
		case reflect.String:
			result = any(text).(T)
		default:
			err = UnmarshalString(text, &result, JsonNumDefault)
		}
		if err != nil {
			return defVal, err
		}
		return result, nil
	}
	return defVal, nil
}

func SetFieldBy[T any](field *T, items map[string]interface{}, key string, defVal T) {
	if field == nil {
		panic(fmt.Sprintf("field can not be nil for key: %s", key))
	}
	val := GetMapVal(items, key, defVal)
	if !IsNil(val) {
		*field = val
	}
}

func OmitMapKeys(items map[string]interface{}, keys ...string) {
	for _, k := range keys {
		if _, ok := items[k]; ok {
			delete(items, k)
		}
	}
}

func MapValStr(input map[string]interface{}) map[string]string {
	result := make(map[string]string)

	for key, value := range input {
		switch v := value.(type) {
		case nil:
			result[key] = ""
		case bool:
			result[key] = fmt.Sprintf("%v", v)
		case int:
			result[key] = strconv.Itoa(v)
		case int64:
			result[key] = strconv.FormatInt(v, 10)
		case float32:
			result[key] = fmt.Sprintf("%f", v)
		case float64:
			result[key] = strconv.FormatFloat(v, 'f', -1, 64)
		case string:
			result[key] = v
		default:
			data, _ := MarshalString(v)
			result[key] = data
		}
	}

	return result
}

func KeysOfMap[M ~map[K]V, K comparable, V any](m M) []K {
	r := make([]K, 0, len(m))
	for k := range m {
		r = append(r, k)
	}
	return r
}

func ValsOfMap[M ~map[K]V, K comparable, V any](m M) []V {
	r := make([]V, 0, len(m))
	for _, v := range m {
		r = append(r, v)
	}
	return r
}

func ValsOfMapBy[M ~map[K]V, K comparable, V any](m M, keys []K) []V {
	r := make([]V, 0, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok {
			r = append(r, v)
		}
	}
	return r
}

/*
IsNil 判断是否为nil

	golang中类型和值是分开存储的，如果一个指针有类型，值为nil，直接判断==nil会返回false
*/
func IsNil(i interface{}) bool {
	if i == nil {
		return true
	}
	switch reflect.TypeOf(i).Kind() {
	case reflect.Ptr, reflect.Map, reflect.Array, reflect.Chan, reflect.Slice:
		return reflect.ValueOf(i).IsNil()
	default:
		return false
	}
}

/*
ByteToStruct
将[]byte类型的chan通道，转为指定类型通道
*/
func ByteToStruct[T any](byteChan <-chan []byte, outChan chan<- T, numType int) {
	defer close(outChan)

	for b := range byteChan {
		// 初始化目标类型的值
		var val T
		// 解析数据
		err := Unmarshal(b, &val, numType)
		if err != nil {
			log.Error("Error unmarshalling chan", zap.Error(err))
			continue // or handle the error as necessary
		}
		outChan <- val
	}
}

const (
	JsonNumDefault = 0 // equal to JsonNumFloat
	JsonNumFloat   = 0 // parse number in json to float64
	JsonNumStr     = 1 // keep number in json as json.Number type
	JsonNumAuto    = 2 // auto parse json.Number to int64/float64 in []interface{} map[string]interface{}
)

var (
	Sonic = sonic.Config{
		EncodeNullForInfOrNan: true,
	}.Froze()
)

/*
UnmarshalString decode json (big int as float64)

numType: JsonNumDefault(JsonNumFloat), JsonNumStr, JsonNumAuto
*/
func UnmarshalString(text string, out interface{}, numType int) error {
	return Unmarshal([]byte(text), out, numType)
}

/*
Unmarshal decode json

numType: JsonNumDefault(JsonNumFloat), JsonNumStr, JsonNumAuto
*/
func Unmarshal(data []byte, out interface{}, numType int) error {
	if numType == JsonNumDefault {
		return sonic.Unmarshal(data, out)
	}
	dec := decoder.NewStreamDecoder(bytes.NewReader(data))
	if numType == JsonNumAuto {
		dec.UseInt64()
	} else {
		dec.UseNumber()
	}
	return dec.Decode(out)
}

// UnmarshalStringMap decodes text into out and keeps the text itself as the lazily parsed Info.
func UnmarshalStringMap(text string, out interface{}) (*Info, error) {
	data := []byte(text)
	if err := Unmarshal(data, out, JsonNumDefault); err != nil {
		return nil, err
	}
	return NewInfo(data), nil
}

// UnmarshalStringMapArr decodes a JSON array text into out and keeps each row's text as its Info.
func UnmarshalStringMapArr(text string, out interface{}) ([]*Info, error) {
	data := []byte(text)
	if err := Unmarshal(data, out, JsonNumDefault); err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err := sonic.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	slab := make([]Info, len(rows))
	infos := make([]*Info, len(rows))
	for i, row := range rows {
		slab[i].raw = row
		infos[i] = &slab[i]
	}
	return infos, nil
}

func Marshal(v any) ([]byte, error) {
	return Sonic.Marshal(v)
}

func MarshalString(v any) (string, error) {
	data, err := Sonic.MarshalToString(v)
	if err != nil {
		return "", err
	}
	return data, nil
}

func DecodeStructMap(input, output interface{}, tag string) error {
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		TagName: tag,
		Squash:  true,
		Result:  output,
	})
	if err != nil {
		return err
	}
	return dec.Decode(input)
}

func ToStdMap[T any](m map[string]T) map[string]interface{} {
	var result = make(map[string]interface{})
	for k, v := range m {
		result[k] = v
	}
	return result
}

/*
ParseJsonNumber

parse json.Number to int64/float64 in *[]interface{} *map[string]interface{}
*/
func ParseJsonNumber(data interface{}) error {
	_, err := parseJsonNumber(data)
	return err
}

func parseJsonNumber(data interface{}) (interface{}, error) {
	switch value := data.(type) {
	case *map[string]interface{}:
		m := *value
		for k, v := range m {
			val, err := parseJsonNumber(v)
			if err != nil {
				return nil, err
			}
			m[k] = val
		}
		return value, nil
	case *[]interface{}:
		arr := *value
		for i, v := range arr {
			val, err := parseJsonNumber(v)
			if err != nil {
				return nil, err
			}
			arr[i] = val
		}
		return value, nil
	case json.Number:
		if !strings.ContainsRune(string(value), '.') {
			if intValue, err := value.Int64(); err == nil {
				return intValue, nil
			}
		}
		if floatValue, err := value.Float64(); err == nil {
			return floatValue, nil
		} else {
			return nil, errors.New("invalid json.Number value")
		}
	default:
		return value, nil
	}
}

func MD5(data []byte) string {
	hash := md5.New()
	hash.Write(data)
	hashInBytes := hash.Sum(nil)

	return hex.EncodeToString(hashInBytes)
}

func GetSystemEnvProxy() string {
	proxyEnvVars := []string{
		"HTTPS_PROXY",
		"HTTP_PROXY",
	}

	for _, envVar := range proxyEnvVars {
		proxyStr := os.Getenv(envVar)
		if proxyStr != "" {
			return proxyStr
		}
	}

	return ""
}

// ProxyInfo 包含代理服务器的详细信息
type ProxyInfo struct {
	Host     string
	Port     string
	Protocol string // http, https, socks等
}

// GetSystemProxy 获取系统代理设置
func GetSystemProxy() (*ProxyInfo, error) {
	switch runtime.GOOS {
	case "windows":
		return getWindowsProxy()
	case "darwin":
		return getMacOSProxy()
	case "linux":
		return getLinuxProxy()
	default:
		log.Warn("GetSystemProxy unsupported", zap.String("os", runtime.GOOS))
		return nil, nil
	}
}

// getWindowsProxy 从 Windows 注册表获取代理设置
func getWindowsProxy() (*ProxyInfo, error) {
	cmd := exec.Command("reg", "query", "HKEY_CURRENT_USER\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings")
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	proxyEnable := false
	var proxyServer string

	for _, line := range strings.Split(string(output), "\n") {
		if strings.Contains(line, "ProxyEnable") {
			proxyEnable = strings.Contains(line, "0x1")
		}
		if strings.Contains(line, "ProxyServer") {
			parts := strings.Split(line, "REG_SZ")
			if len(parts) > 1 {
				proxyServer = strings.TrimSpace(parts[1])
			}
		}
	}

	if !proxyEnable || proxyServer == "" {
		return nil, nil
	}

	// 解析代理服务器字符串
	parts := strings.Split(proxyServer, ":")
	if len(parts) != 2 {
		return nil, errors.New("invalid proxy server format")
	}

	return &ProxyInfo{
		Host:     parts[0],
		Port:     parts[1],
		Protocol: "http", // Windows 注册表通常只返回 HTTP 代理
	}, nil
}

// getMacOSProxy reads the system HTTP proxy from `scutil --proxy` (the dynamic store: no automation permission and
// no AppleScript dictionary are involved).
func getMacOSProxy() (*ProxyInfo, error) {
	output, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return nil, err
	}
	return parseScutilProxy(string(output)), nil
}

// parseScutilProxy returns the enabled HTTP proxy of a `scutil --proxy` dictionary ("  HTTPEnable : 1" lines), nil
// when it is off or incomplete.
func parseScutilProxy(text string) *ProxyInfo {
	vals := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(line, " : "); ok {
			vals[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if vals["HTTPEnable"] != "1" || vals["HTTPProxy"] == "" || vals["HTTPPort"] == "" {
		return nil
	}
	return &ProxyInfo{Host: vals["HTTPProxy"], Port: vals["HTTPPort"], Protocol: "http"}
}

// getLinuxProxy 从 Linux 系统获取代理设置
func getLinuxProxy() (*ProxyInfo, error) {
	// 尝试使用 gsettings
	cmd := exec.Command("gsettings", "get", "org.gnome.system.proxy", "mode")
	output, err := cmd.Output()
	if err == nil && strings.Contains(string(output), "manual") {
		// 如果是手动模式，获取 HTTP 代理
		cmd = exec.Command("gsettings", "get", "org.gnome.system.proxy.http", "host")
		host, err := cmd.Output()
		if err != nil {
			return nil, err
		}

		cmd = exec.Command("gsettings", "get", "org.gnome.system.proxy.http", "port")
		port, err := cmd.Output()
		if err != nil {
			return nil, err
		}

		hostStr := strings.Trim(strings.TrimSpace(string(host)), "'")
		portStr := strings.Trim(strings.TrimSpace(string(port)), "'")

		if hostStr != "" && portStr != "" {
			return &ProxyInfo{
				Host:     hostStr,
				Port:     portStr,
				Protocol: "http",
			}, nil
		}
	}

	// 如果 gsettings 失败，尝试使用 NetworkManager
	cmd = exec.Command("nmcli", "-t", "-f", "proxy.http.method,proxy.http.url", "connection", "show", "--active")
	output, err = cmd.Output()
	if err == nil {
		lines := strings.Split(string(output), "\n")
		for _, line := range lines {
			parts := strings.Split(line, ":")
			if len(parts) == 2 && parts[0] == "manual" {
				// 解析 URL
				proxyURL := strings.TrimSpace(parts[1])
				if proxyURL != "" {
					// 假设 URL 格式为 http://host:port
					urlParts := strings.Split(proxyURL, ":")
					if len(urlParts) == 3 {
						return &ProxyInfo{
							Host:     strings.TrimPrefix(urlParts[1], "//"),
							Port:     urlParts[2],
							Protocol: "http",
						}, nil
					}
				}
			}
		}
	}

	return nil, nil
}
