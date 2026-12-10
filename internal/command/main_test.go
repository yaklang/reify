package command_test

import (
	"os"
	"testing"
)

// TestMain keeps the durable project cache out of the user's home directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "reify-test-store-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("YAKIT_HOME", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
