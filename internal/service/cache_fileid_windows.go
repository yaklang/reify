//go:build windows

package service

import (
	"fmt"
	"os"
	"syscall"
)

func fileIdentityID(f *os.File, _ os.FileInfo) string {
	if f == nil {
		return ""
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return ""
	}
	return fmt.Sprintf("win:%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
}
