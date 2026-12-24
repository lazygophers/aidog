package db

import "time"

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
	_, err := d.Log.Write.Exec("INSERT INTO api_call_log (created_at, command, status_code, success, duration_ms, user_agent, source) VALUES (?,?,?,?,?,?,?)",
		time.Now().UnixMilli(), command, status, status < 400, durationMs, userAgent, source)
	return err
}

// ListApiCallLogs returns the newest rows first.
func ListApiCallLogs(d *DB, limit int64) ([]ApiCallLog, error) {
	rows, err := d.Log.Read.Query("SELECT id, created_at, command, status_code, success, duration_ms, user_agent, source FROM api_call_log ORDER BY created_at DESC, id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApiCallLog{}
	for rows.Next() {
		var l ApiCallLog
		if err := rows.Scan(&l.ID, &l.CreatedAt, &l.Command, &l.StatusCode, &l.Success, &l.DurationMs, &l.UserAgent, &l.Source); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
