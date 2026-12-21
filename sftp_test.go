package main

import (
	"runtime"
	"testing"
)

func TestSuggestedFilename(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, remote, want string }{
		{"unicode", "Отчёт за апрель.csv", "Отчёт за апрель.csv"},
		{"hidden", ".env", ".env"},
		{"parent", "..", "download"},
		{"path", "a/b", "download"},
		{"share", `\\server\file.txt`, "download"},
		{"alternate stream", "a.txt:data", "download"},
		{"control", "b\x00.txt", "download"},
		{"direction override", "a\u202etxt.exe", "download"},
		{"trailing dot", "report.", "download"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := suggestedFilename(tc.remote); got != tc.want {
				t.Errorf("suggestedFilename(%q) = %q, want %q", tc.remote, got, tc.want)
			}
		})
	}
	if runtime.GOOS == "windows" && suggestedFilename("NUL.txt") != "download" {
		t.Error("Windows device proposed to save dialog")
	}
}
