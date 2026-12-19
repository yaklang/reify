package crossarchgate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

type baselineDoc struct {
	SchemaVersion int                 `json:"schema_version"`
	Policy        map[string]any      `json:"policy"`
	Snapshot      baselineSnapshot    `json:"snapshot"`
	Arches        map[string]archSpec `json:"arches"`
	Functions     map[string]string   `json:"functions"`
	FrozenMatches []frozenMatchEntry  `json:"frozen_matches"`
	KnownFailures []knownFailureEntry `json:"known_failures"`
}

type baselineSnapshot struct {
	RunID     string `json:"run_id"`
	CSVFile   string `json:"csv_file"`
	CSVSHA256 string `json:"csv_sha256"`
	JSONFile  string `json:"json_file"`
}

type archSpec struct {
	Bits          int      `json:"bits"`
	ByteOrder     string   `json:"byte_order"`
	ELFClass      string   `json:"elf_class"`
	ELFData       string   `json:"elf_data"`
	ELFMachine    string   `json:"elf_machine"`
	DetectAliases []string `json:"detect_aliases"`
}

type frozenMatchEntry struct {
	Arch     string `json:"arch"`
	Function string `json:"function"`
	Expected string `json:"expected"`
}

type knownFailureEntry struct {
	ID          string `json:"id"`
	Ticket      string `json:"ticket"`
	Arch        string `json:"arch"`
	Function    string `json:"function"`
	Category    string `json:"category"`
	Stage       string `json:"stage"`
	Fingerprint string `json:"fingerprint"`
	Owner       string `json:"owner"`
	ReviewDate  string `json:"review_date"`
	EvidenceURL string `json:"evidence_url"`
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate caller file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestFrozenBaselineIntegrity(t *testing.T) {
	root := repoRoot(t)
	baseDir := filepath.Join(root, "testdata", "crossarch")
	raw, err := os.ReadFile(filepath.Join(baseDir, "baseline.json"))
	if err != nil {
		t.Fatalf("read baseline.json: %v", err)
	}
	var doc baselineDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse baseline.json: %v", err)
	}
	if doc.SchemaVersion != 1 {
		t.Fatalf("schema_version=%d, want 1", doc.SchemaVersion)
	}
	if len(doc.Arches) != 8 {
		t.Fatalf("arches=%d, want 8", len(doc.Arches))
	}
	if len(doc.Functions) != 4 {
		t.Fatalf("functions=%d, want 4", len(doc.Functions))
	}
	if doc.Arches["s390x"].ByteOrder != "big" || doc.Arches["s390x"].ELFData != "ELFDATA2MSB" {
		t.Fatalf("s390x endianness must be big/ELFDATA2MSB, got %+v", doc.Arches["s390x"])
	}
	for _, leArch := range []string{"amd64", "arm64", "386", "arm", "riscv64", "mips64el", "ppc64le"} {
		spec, ok := doc.Arches[leArch]
		if !ok || spec.ByteOrder != "little" || spec.ELFData != "ELFDATA2LSB" {
			t.Fatalf("%s endianness must be little/ELFDATA2LSB, got %+v", leArch, spec)
		}
	}

	csvRaw, err := os.ReadFile(filepath.Join(baseDir, doc.Snapshot.CSVFile))
	if err != nil {
		t.Fatalf("read historical csv: %v", err)
	}
	normalized := strings.ReplaceAll(string(csvRaw), "\r\n", "\n")
	sum := sha256.Sum256([]byte(normalized))
	gotHash := hex.EncodeToString(sum[:])
	const wantHash = "18bff66194d22378be2f9835b75ebe5ddcf2b4bb5be53cc494c98157d894fe7f"
	if gotHash != wantHash || doc.Snapshot.CSVSHA256 != wantHash {
		t.Fatalf("historical CSV sha256 mismatch: file=%s json=%s want=%s", gotHash, doc.Snapshot.CSVSHA256, wantHash)
	}

	if len(doc.FrozenMatches) != 12 {
		t.Fatalf("frozen_matches=%d, want 12", len(doc.FrozenMatches))
	}
	if len(doc.KnownFailures) != 20 {
		t.Fatalf("known_failures=%d, want 20", len(doc.KnownFailures))
	}

	seen := map[string]string{}
	for _, fm := range doc.FrozenMatches {
		key := fm.Arch + "/" + fm.Function
		if _, dup := seen[key]; dup {
			t.Fatalf("duplicate key %s", key)
		}
		seen[key] = "frozen"
	}
	isoDate := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	seenIDs := map[string]bool{}
	for _, kf := range doc.KnownFailures {
		key := kf.Arch + "/" + kf.Function
		if prev, dup := seen[key]; dup {
			t.Fatalf("key %s duplicated across %s and known_failures", key, prev)
		}
		seen[key] = "known"
		if seenIDs[kf.ID] {
			t.Fatalf("duplicate known failure ID %s", kf.ID)
		}
		seenIDs[kf.ID] = true
		if kf.Owner == "" || kf.Fingerprint == "" || kf.EvidenceURL == "" || !isoDate.MatchString(kf.ReviewDate) {
			t.Fatalf("incomplete known failure metadata for %s: %+v", kf.ID, kf)
		}
	}
	if len(seen) != 32 {
		t.Fatalf("total partitioned keys=%d, want 32", len(seen))
	}
	for i := 1; i <= 20; i++ {
		id := fmt.Sprintf("X%02d", i)
		if !seenIDs[id] {
			t.Fatalf("missing CI-02 known failure ID %s", id)
		}
	}
}

func TestWorkflowAndScriptContracts(t *testing.T) {
	root := repoRoot(t)
	wfBytes, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "cross-arch-diff.yml"))
	if err != nil {
		t.Fatalf("read workflow: %v", err)
	}
	wf := string(wfBytes)
	for _, want := range []string{
		"workflow_dispatch:",
		"schedule:",
		"pull_request:",
		"fail-fast: false",
		"if: always()",
		"actions/upload-artifact@v4",
		"actions/download-artifact@v4",
		"aggregate-non-regression:",
		"aggregate-all-semantic:",
		"--check-baseline-policy",
		"--allow-known",
		"--matrix-outcome",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("workflow missing required clause %q", want)
		}
	}
	// Ensure restrictive pull_request paths filter was removed.
	if strings.Contains(wf, "internal/backend/native/**") {
		t.Errorf("workflow still contains old restrictive native-only paths filter")
	}

	shBytes, err := os.ReadFile(filepath.Join(root, "scripts", "cross-arch-diff.sh"))
	if err != nil {
		t.Fatalf("read cross-arch-diff.sh: %v", err)
	}
	sh := string(shBytes)
	if strings.Contains(sh, "\r") {
		t.Errorf("scripts/cross-arch-diff.sh must use LF line endings")
	}
	if !strings.Contains(sh, `STRICT_DIFF="${STRICT_DIFF:-1}"`) {
		t.Errorf("scripts/cross-arch-diff.sh must default STRICT_DIFF=1")
	}
	for _, line := range strings.Split(sh, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, forbidden := range []string{"[NOTE]", "[PASS]", "[SKIP]"} {
			if strings.Contains(trimmed, forbidden) {
				t.Errorf("executable line in cross-arch-diff.sh contains forbidden tag %s: %s", forbidden, trimmed)
			}
		}
	}
}

func findPython3() string {
	candidates := []string{}
	if envPy := strings.TrimSpace(os.Getenv("PYTHON_BIN")); envPy != "" {
		candidates = append(candidates, envPy)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "python3.12.exe"))
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "python3.12"))
	}
	candidates = append(candidates, "python3", "python")

	for _, cand := range candidates {
		path, err := exec.LookPath(cand)
		if err != nil {
			continue
		}
		out, err := exec.Command(path, "-c", "import sys; print(sys.version_info.major, sys.version_info.minor)").Output()
		if err != nil {
			continue
		}
		var major, minor int
		if n, _ := fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &major, &minor); n == 2 && major == 3 && minor >= 8 {
			return path
		}
	}
	return ""
}

func TestPythonGateAndAdversarialSuite(t *testing.T) {
	py := findPython3()
	if py == "" {
		t.Skip("python 3.8+ not found in PATH")
	}
	root := repoRoot(t)

	t.Run("selftest", func(t *testing.T) {
		cmd := exec.Command(py, filepath.Join(root, "scripts", "cross_arch_gate.py"))
		cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1", "PYTHONDONTWRITEBYTECODE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cross_arch_gate.py selftest failed: %v\n%s", err, string(out))
		}
		if !strings.Contains(string(out), "SELFTEST OK") {
			t.Fatalf("unexpected selftest output:\n%s", string(out))
		}
	})

	t.Run("adversarial_suite", func(t *testing.T) {
		cmd := exec.Command(py, filepath.Join(root, "scripts", "test_cross_arch_gate.py"), "-v")
		cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1", "PYTHONDONTWRITEBYTECODE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("test_cross_arch_gate.py failed: %v\n%s", err, string(out))
		}
	})
}
