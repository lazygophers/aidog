package db

import (
	"time"

	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/apicalllog"
)

// 管理接口调用记录。只存元数据，不存请求与响应正文。
//
//tsgen:export
type ApiCallLog struct {
	ID int64 `json:"id"`
	// 毫秒 Unix。
	CreatedAt int64 `json:"created_at"`
	// 命令名（`/api/rpc/<命令>` 末段）；`events` / `ui` 为非命令路径。
	Command    string `json:"command"`
	StatusCode int32  `json:"status_code"`
	// status < 400。
	Success    bool   `json:"success"`
	DurationMs int64  `json:"duration_ms"`
	UserAgent  string `json:"user_agent"`
	// `third_party`（第三方）| `settings_test`（设置页测试面板）。
	Source string `json:"source"`
}

// InsertApiCallLog records one management call; success is status < 400.
func InsertApiCallLog(d *DB, command string, status int, durationMs int64, userAgent, source string) error {
	return d.Log.Writer.ApiCallLog.Create().SetCreatedAt(time.Now().UnixMilli()).SetCommand(command).SetStatusCode(int64(status)).
		SetSuccess(status < 400).SetDurationMs(durationMs).SetUserAgent(userAgent).SetSource(source).Exec(Bg)
}

// ListApiCallLogs returns the newest rows first.
func ListApiCallLogs(d *DB, limit int64) ([]ApiCallLog, error) {
	out := []ApiCallLog{}
	err := d.Log.Reader.ApiCallLog.Query().Order(logdb.Desc(apicalllog.FieldCreatedAt, apicalllog.FieldID)).Limit(int(limit)).
		Select(apicalllog.Columns...).Scan(Bg, &out)
	return out, err
}
