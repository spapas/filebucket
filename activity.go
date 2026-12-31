package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	activityFileName = hiddenPrefix + "activity.log"
	maxActivityBytes = 1 << 20
	maxActivityLines = 200
)

// Log appends one line to the hidden activity log, rotating at 1 MiB.
func (s *Store) Log(action, detail string) {
	if action == "" {
		return
	}
	detail = strings.NewReplacer("\n", " ", "\r", " ").Replace(detail)
	line := time.Now().UTC().Format(time.RFC3339) + " " + action + " " + detail + "\n"
	full := filepath.Join(s.root, activityFileName)
	if info, err := os.Stat(full); err == nil && info.Size() > maxActivityBytes {
		_ = os.Rename(full, full+".1")
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

func (s *Store) Activity(limit int) ([]string, error) {
	if limit <= 0 {
		limit = maxActivityLines
	}
	b, err := os.ReadFile(filepath.Join(s.root, activityFileName))
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	text := strings.TrimRight(string(b), "\n")
	if text == "" {
		return []string{}, nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines, nil
}
