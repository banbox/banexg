# 说明
此日志记录主要代码来自https://github.com/milvus-io/milvus/tree/master/pkg/log

# 如何使用
```go
imports github.com/banbox/banexg/log

// Optional
log.SetupByArgs(true, "D:/test.log")
log.Debugf("debug msg")
log.Infof("debug msg")
```
### Display timezone

Text and JSON logs format timestamps and time fields with a numeric UTC offset.
The default is the host timezone captured at initialization. Applications can
call `log.SetDisplayLocation` to change the process default, or set
`log.Config.DisplayLocation` for one logger. Timezone conversion happens at
output. Exchange timestamps and symbol expiry dates use UTC.
