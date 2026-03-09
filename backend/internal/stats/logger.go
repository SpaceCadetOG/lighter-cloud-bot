package stats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type EventLogger struct {
	mu        sync.Mutex
	path      string
	toStdout  bool
	enabled   bool
	simulated bool
}

func NewEventLogger(path string, enabled, toStdout, simulated bool) *EventLogger {
	return &EventLogger{path: path, enabled: enabled, toStdout: toStdout, simulated: simulated}
}

func (l *EventLogger) Emit(event Event) {
	if l == nil || !l.enabled {
		return
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	if !event.Simulated {
		event.Simulated = l.simulated
	}
	blob, err := json.Marshal(event)
	if err != nil {
		return
	}
	if l.toStdout {
		fmt.Println(string(blob))
	}
	if l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.Write(append(blob, '\n'))
}
