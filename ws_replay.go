package banexg

import (
	"compress/gzip"
	"encoding/gob"
	"math"
	"os"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

func (e *Exchange) CloseWsFile() {
	if e.WsFile != nil {
		err_ := e.WsFile.Close()
		if err_ != nil {
			log.Error("close ws file fail", zap.Error(err_))
		}
		e.WsFile = nil
	}
}

func (e *Exchange) SetDump(path string) *errs.Error {
	if path == "" {
		if e.WsEncoder != nil {
			if len(e.WsCache) > 0 {
				err_ := e.WsEncoder.Encode(e.WsCache)
				if err_ != nil {
					log.Error("dump ws cache fail", zap.Error(err_))
				}
			}
			e.WsEncoder = nil
			err_ := e.WsWriter.Close()
			if err_ != nil {
				log.Error("write ws cache fail", zap.Error(err_))
			}
			e.WsWriter = nil
			e.CloseWsFile()
		}
		return nil
	}
	if e.WsDecoder != nil {
		return errs.NewMsg(errs.CodeRunTime, "cannot dump in replay mode")
	}
	// dump websocket messages for replay later
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return errs.New(errs.CodeIOWriteFail, err)
	}
	e.WsFile = file
	e.WsCache = nil
	e.WsWriter = gzip.NewWriter(file)
	e.WsEncoder = gob.NewEncoder(e.WsWriter)
	return nil
}

func (e *Exchange) SetReplay(path string) *errs.Error {
	if path == "" {
		if e.WsDecoder != nil {
			e.WsDecoder = nil
			err := e.WsReader.Close()
			if err != nil {
				return errs.New(errs.CodeIOReadFail, err)
			}
			e.WsReader = nil
			e.CloseWsFile()
		}
		return nil
	}
	// replay ws message with dumped file
	if e.WsEncoder != nil {
		return errs.NewMsg(errs.CodeRunTime, "cannot set replay in dump mode !")
	}
	file, err := os.Open(path)
	if err != nil {
		return errs.New(errs.CodeIOReadFail, err)
	}
	e.WsFile = file
	e.WsCache = nil
	e.WsReader, err = gzip.NewReader(file)
	if err != nil {
		return errs.New(errs.CodeIOReadFail, err)
	}
	e.WsDecoder = gob.NewDecoder(e.WsReader)
	return nil
}

func (e *Exchange) DumpWS(name string, data interface{}) {
	if e.WsEncoder == nil || data == nil {
		return
	}
	dataStr, err_ := utils.MarshalString(data)
	if err_ != nil {
		log.Warn("marshal data fail for DumpWs", zap.String("name", name), zap.Error(err_))
		return
	}
	item := &WsLog{
		Name:    name,
		TimeMS:  bntp.UTCStamp(),
		Content: dataStr,
	}
	e.WsCache = append(e.WsCache, item)
	if len(e.WsCache) > e.WsBatchSize {
		rows := e.WsCache
		e.WsCache = nil
		go func() {
			e.wsCacheLock.Lock()
			defer e.wsCacheLock.Unlock()
			err := e.WsEncoder.Encode(rows)
			if err != nil {
				log.Error("dump ws cache fail", zap.Error(err))
			}
		}()
	}
}

func (e *Exchange) GetReplayTo() int64 {
	if e.WsNextMS == 0 {
		if len(e.WsCache) == 0 {
			e.WsCache = make([]*WsLog, 0, e.WsBatchSize)
			if err := e.WsDecoder.Decode(&e.WsCache); err != nil {
				e.WsNextMS = math.MaxInt64
				return e.WsNextMS
			}
		}
		if len(e.WsCache) > 0 {
			e.WsNextMS = e.WsCache[0].TimeMS
		} else {
			e.WsNextMS = math.MaxInt64
		}
	}
	return e.WsNextMS
}

func (e *Exchange) ReplayOne() *errs.Error {
	if e.WsNextMS == math.MaxInt64 {
		return nil
	}
	item := e.WsCache[0]
	e.WsCache = e.WsCache[1:]
	e.WsNextMS = 0
	e.WsReplayTo = item.TimeMS
	handle := e.ReplayHandle(item.Name)
	if handle == nil {
		log.Warn("no ws replay handle found", zap.String("for", item.Name), zap.String("exg", e.Name))
		return nil
	}
	return handle(item)
}

// ReplayHandle returns the replay handler of a recorded entry: WsReplayFn[name], or for the raw frames ("wsMsg")
// the built-in one that hands the frame to the client that received it, so adapters need no handler of their own.
// nil when there is none.
func (e *Exchange) ReplayHandle(name string) func(item *WsLog) *errs.Error {
	if handle, ok := e.WsReplayFn[name]; ok {
		return handle
	}
	if name != "wsMsg" {
		return nil
	}
	return func(item *WsLog) *errs.Error {
		var arr []string // [url, marketType, account, frame] as dumped by WsClient
		if err := utils.UnmarshalString(item.Content, &arr, utils.JsonNumDefault); err != nil {
			return errs.New(errs.CodeUnmarshalFail, err)
		}
		if len(arr) < 4 {
			return errs.NewMsg(errs.CodeParamInvalid, "wsMsg content invalid")
		}
		client, err := e.GetClient(arr[0], arr[1], arr[2])
		if err != nil {
			return err
		}
		client.HandleRawMsg([]byte(arr[3]))
		return nil
	}
}

func (e *Exchange) ReplayAll() *errs.Error {
	if e.WsFile == nil {
		return errs.NewMsg(errs.CodeRunTime, "Replay not initialized")
	}
	var counts = make(map[string]int)
	for {
		var bads = make(map[string]bool)
		for _, item := range e.WsCache {
			oldNum, _ := counts[item.Name]
			counts[item.Name] = oldNum + 1
			e.WsReplayTo = item.TimeMS
			handle := e.ReplayHandle(item.Name)
			if handle == nil {
				bads[item.Name] = true
				continue
			}
			err := handle(item)
			if err != nil {
				return err
			}
		}
		if len(bads) > 0 {
			fails := utils.KeysOfMap(bads)
			log.Warn("no ws replay handle found", zap.Strings("for", fails), zap.String("exg", e.Name))
		}
		e.WsCache = make([]*WsLog, 0, e.WsBatchSize)
		if err_ := e.WsDecoder.Decode(&e.WsCache); err_ != nil {
			// read done
			break
		}
	}
	log.Debug("replay counts", zap.Any("r", counts))
	return nil
}

type WsLog struct {
	Name    string `json:"name,omitempty"`
	TimeMS  int64  `json:"timeMS,omitempty"`
	Content string `json:"content,omitempty"`
}

// IsReplay reports whether the instance replays a recorded dump: adapters must then not touch the network.
func (e *Exchange) IsReplay() bool {
	return e.WsDecoder != nil
}
