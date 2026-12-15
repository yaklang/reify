package crossarchgate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCI02StrictHarnessAndAdversarialSuite(t *testing.T) {
	py := findPython3()
	if py == "" {
		t.Skip("python 3.8+ not found in PATH")
	}
	root := repoRoot(t)

	for _, rel := range []string{
		filepath.Join("scripts", "cross_arch_strict.py"),
		filepath.Join("scripts", "test_cross_arch_strict.py"),
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if strings.Contains(string(raw), "\r") {
			t.Errorf("%s must use LF line endings", rel)
		}
	}

	t.Run("strict_selftest", func(t *testing.T) {
		cmd := exec.Command(py, filepath.Join(root, "scripts", "cross_arch_strict.py"), "--selftest")
		cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1", "PYTHONDONTWRITEBYTECODE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cross_arch_strict.py --selftest failed: %v\n%s", err, string(out))
		}
		if !strings.Contains(string(out), "CI02 STRICT SELFTEST OK") {
			t.Fatalf("unexpected strict selftest output:\n%s", string(out))
		}
	})

	t.Run("strict_adversarial_unittest", func(t *testing.T) {
		cmd := exec.Command(py, filepath.Join(root, "scripts", "test_cross_arch_strict.py"), "-v")
		cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1", "PYTHONDONTWRITEBYTECODE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("test_cross_arch_strict.py failed: %v\n%s", err, string(out))
		}
	})
}
