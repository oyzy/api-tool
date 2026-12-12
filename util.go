package main

import (
	"fmt"
	"strings"
)

// plainNotes strips the Markdown a release body is written in down to what a
// Paragraph can show, and caps its length.
func plainNotes(notes string, limit int) string {
	var lines []string
	for _, line := range strings.Split(notes, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "#")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.TrimSpace(line)
		if line == "" {
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				continue
			}
		}
		lines = append(lines, line)
	}
	out := strings.Join(lines, "\n")
	if runes := []rune(out); len(runes) > limit {
		out = string(runes[:limit]) + "…"
	}
	return out
}

func allIndices(n int) []int {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	return idx
}

func removeKV(items *[]kv, i int) {
	if i < 0 || i >= len(*items) {
		return
	}
	*items = append((*items)[:i], (*items)[i+1:]...)
}

func formatSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
