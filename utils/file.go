package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

func WriteFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer file.Close()

	// 将字符串写入文件
	_, err = file.Write(data)
	if err != nil {
		return err
	}

	// 将文件的缓冲区内容刷新到磁盘
	err = file.Sync()
	if err != nil {
		return err
	}
	return nil
}

func WriteJsonFile(path string, data interface{}) error {
	bytes, err := Marshal(data)
	if err != nil {
		return err
	}
	return WriteFile(path, bytes)
}

func ReadFile(path string) ([]byte, error) {
	_, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// 读取文件内容
	stat, _ := file.Stat()
	fileSize := stat.Size()
	content := make([]byte, fileSize)
	_, err = file.Read(content)
	if err != nil {
		return nil, err
	}
	return content, nil
}

/*
ReadJsonFile

numType: JsonNumDefault(JsonNumFloat), JsonNumStr, JsonNumAuto
*/
func ReadJsonFile(path string, obj interface{}, numType int) error {
	data, err := ReadFile(path)
	if err != nil {
		return err
	}
	return Unmarshal(data, obj, numType)
}

func WriteCacheFile(key, content string, expSecs int) *errs.Error {
	cacheDir, err := GetCacheDir()
	if err != nil {
		return errs.New(errs.CodeIOReadFail, err)
	}
	// a process with a new home directory (a service or container account) has no user cache directory yet
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return errs.New(errs.CodeIOWriteFail, err)
	}
	path := filepath.Join(cacheDir, "banexg_"+key)
	file, err := os.Create(path)
	if err != nil {
		return errs.New(errs.CodeIOWriteFail, err)
	}
	expireAt := int64(0)
	if expSecs > 0 {
		expireAt = time.Now().UnixMilli() + int64(expSecs)*1000
	}
	_, err = file.WriteString(fmt.Sprintf("%v\n", expireAt))
	if err != nil {
		return errs.New(errs.CodeIOWriteFail, err)
	}
	_, err = file.WriteString(content)
	if err != nil {
		return errs.New(errs.CodeIOWriteFail, err)
	}
	err = file.Close()
	if err != nil {
		return errs.New(errs.CodeIOWriteFail, err)
	}
	return nil
}

func ReadCacheFile(key string) (string, *errs.Error) {
	cacheDir, err := GetCacheDir()
	if err != nil {
		return "", errs.New(errs.CodeIOReadFail, err)
	}
	path := filepath.Join(cacheDir, "banexg_"+key)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errs.New(errs.CodeIOReadFail, err)
	}
	fileText := string(data)
	sepIdx := strings.Index(fileText, "\n")
	if sepIdx <= 0 {
		return "", errs.NewMsg(errs.CodeInvalidData, "newLineIdx should > 0, current: %v", sepIdx)
	}
	expireMS, err := strconv.ParseInt(fileText[:sepIdx], 10, 64)
	if err != nil {
		return "", errs.New(errs.CodeInvalidData, err)
	}
	content := fileText[sepIdx+1:]
	if expireMS > 0 && expireMS < time.Now().UnixMilli() {
		expDate := time.UnixMilli(expireMS).In(log.DisplayLocation()).Format(time.RFC3339)
		return content, errs.NewMsg(errs.CodeExpired, "expired at: %v", expDate)
	}
	return content, nil
}

func GetCacheDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(homeDir, "AppData", "Local"), nil
	case "darwin": // macOS
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(homeDir, "Library", "Caches"), nil
	default:
		// 默认linux
		// 优先使用 XDG_CACHE_HOME 环境变量
		if xdgCache := os.Getenv("XDG_CACHE_HOME"); xdgCache != "" {
			return xdgCache, nil
		}
		// 回退到 $HOME/.cache
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(homeDir, ".cache"), nil
	}
}
