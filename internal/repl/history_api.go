package repl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// GUIHistory returns newest first from the same per-service history file used
// by both terminal editors.
func GUIHistory(service string, limit int) ([]string, error) {
	base, err := historyPath()
	if err != nil {
		return nil, err
	}
	path, err := serviceHistoryPath(filepath.Dir(base), service)
	if err != nil {
		return nil, err
	}
	lines := loadHistoryLines(path)
	if limit <= 0 || limit > len(lines) {
		limit = len(lines)
	}
	out := make([]string, 0, limit)
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, lines[i])
	}
	return out, nil
}

// RecordGUIHistory shares the CLI secret filter and private per-service file.
func RecordGUIHistory(service, sql string) error {
	sql = strings.TrimSpace(sql)
	if sql == "" || isSensitiveStatement(sql) {
		return nil
	}
	base, err := historyPath()
	if err != nil {
		return err
	}
	path, err := serviceHistoryPath(filepath.Dir(base), service)
	if err != nil {
		return err
	}
	return appendHistory(path, sql)
}

// Only multiline entries need escaping; plain legacy SQL remains readable.
const historyPrefix = "#terox:v1 "

func decodeHistory(line string) string {
	var sql string
	if strings.HasPrefix(line, historyPrefix) && json.Unmarshal([]byte(strings.TrimPrefix(line, historyPrefix)), &sql) == nil {
		return sql
	}
	return line
}
func appendHistory(path, sql string) error {
	if strings.ContainsAny(sql, "\r\n") || strings.HasPrefix(sql, historyPrefix) {
		encoded, err := json.Marshal(sql)
		if err != nil {
			return err
		}
		sql = historyPrefix + string(encoded)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.WriteString(sql + "\n"); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
