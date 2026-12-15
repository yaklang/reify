//go:build unix

package service

import (
	"fmt"
	"os"
	"syscall"
)

func fileIdentityID(_ *os.File, info os.FileInfo) string {
	if info == nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return ""
	}
	return fmt.Sprintf("unix:%x:%x", st.Dev, st.Ino)
}
