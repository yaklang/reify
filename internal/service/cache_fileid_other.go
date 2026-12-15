//go:build !windows && !unix

package service

import "os"

func fileIdentityID(_ *os.File, _ os.FileInfo) string {
	return ""
}
