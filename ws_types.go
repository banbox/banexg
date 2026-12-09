package banexg

/*
**************************   WebSockets   **************************
 */

/*
WsJobInfo
store callback data for calling websocket API. Used for processing when returning results.
调用websocket api时暂存的任务信息。用于返回结果时处理。
*/
type WsJobInfo struct {
	ID      string
	MsgHash string
	Name    string
	Symbols []string
	Method  func(client *WsClient, msg map[string]string, info *WsJobInfo)
	Params  map[string]interface{}
}

/*
WsMsg
表示websocket收到的消息
*/
type WsMsg struct {
	Event   string
	ID      string
	IsArray bool
	Text    string
	Object  map[string]string
	List    []map[string]string
}
