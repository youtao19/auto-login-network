package logger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxLogSize = 2 * 1024 * 1024 // 2 MiB

// Logger writes thread-safe timestamped logs to a rotating file.
type Logger struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	size    int64
	console io.Writer
}

// New opens or creates a log file at path.
func New(path string) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	return &Logger{
		path:    path,
		file:    f,
		size:    size,
		console: os.Stdout,
	}, nil
}

// Path returns the active log file path.
func (l *Logger) Path() string {
	return l.path
}

// Infof writes an informational log entry.
func (l *Logger) Infof(format string, args ...any) {
	l.log("INFO", format, args...)
}

// Warnf writes a warning log entry.
func (l *Logger) Warnf(format string, args ...any) {
	l.log("WARN", format, args...)
}

// Errorf writes an error log entry.
func (l *Logger) Errorf(format string, args ...any) {
	l.log("ERROR", format, args...)
}

// Close closes the underlying log file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *Logger) log(level, format string, args ...any) {
	if l == nil {
		return
	}
	ts := time.Now().Format("2006-01-02 15:04:05")
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("[%s] [%s] %s\r\n", ts, level, msg)

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.console != nil {
		_, _ = io.WriteString(l.console, line)
	}
	if l.file == nil {
		return
	}
	if l.size+int64(len(line)) > maxLogSize {
		_ = l.rotateLocked()
	}
	if n, err := l.file.WriteString(line); err == nil {
		l.size += int64(n)
	}
}

func (l *Logger) rotateLocked() error {
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	oldPath := l.path + ".old"
	_ = os.Remove(oldPath)
	_ = os.Rename(l.path, oldPath)

	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	l.file = f
	l.size = 0
	return nil
}
