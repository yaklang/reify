// Package java adapts github.com/yaklang/javajive to the reify schema. It
// orchestrates archive enumeration and class selection; parsing and
// decompilation stay in javajive.
package java

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yaklang/javajive"
	classparser "github.com/yaklang/javajive/classparser"

	"github.com/yaklang/reify/schema"
)

// Options controls one Java call.
type Options struct {
	// Class selects one class by binary name (a.b.C) or internal name (a/b/C).
	Class string
	// Source decompiles the selected class.
	Source bool
	// MaxClasses caps the listed classes. 0 keeps the default of 200.
	MaxClasses int
	// MaxMembers caps fields and methods per class. 0 means no cap.
	MaxMembers int
}

func (o Options) maxClasses() int {
	if o.MaxClasses < 0 {
		return 0
	}
	if o.MaxClasses == 0 {
		return 200
	}
	return o.MaxClasses
}

// Detect describes a Java input without fully parsing every class.
func Detect(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("detect")
	report.Backend = schema.BackendJavaJive
	report.Kind = schema.KindJava

	stat, err := os.Stat(path)
	if err != nil {
		return report, err
	}
	switch {
	case stat.IsDir():
		report.Format = "directory"
		classes, jars, err := countDirectory(path)
		if err != nil {
			return report, err
		}
		report.Stats = &schema.Stats{ClassesTotal: classes, ElapsedMS: time.Since(started).Milliseconds()}
		if jars > 0 {
			report.AddDiagnostic("info", "nested_archives", fmt.Sprintf("%d archive(s) are not expanded by detect", jars))
		}
	case strings.HasSuffix(strings.ToLower(path), ".class"):
		report.Format = "class"
		class, err := parseClassFile(path)
		if err != nil {
			return report, err
		}
		report.Stats = &schema.Stats{ClassesTotal: 1, ElapsedMS: time.Since(started).Milliseconds()}
		report.Java = &schema.JavaResult{Classes: []schema.JavaClass{convertClass(class)}, TotalClasses: 1}
	default:
		report.Format = "jar"
		reader, err := zip.OpenReader(path)
		if err != nil {
			return report, err
		}
		defer reader.Close()
		classes := 0
		for _, file := range reader.File {
			if isClassEntry(file.Name) {
				classes++
			}
		}
		report.Stats = &schema.Stats{ClassesTotal: classes, ElapsedMS: time.Since(started).Milliseconds()}
	}
	return report, nil
}

// Analyze lists classes and, when asked, decompiles one class.
func Analyze(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("java")
	report.Backend = schema.BackendJavaJive
	report.Kind = schema.KindJava

	stat, err := os.Stat(path)
	if err != nil {
		return report, err
	}
	report.Input.Size = stat.Size()
	result := &schema.JavaResult{}
	var selectedBytes []byte
	var selectedName string

	switch {
	case stat.IsDir():
		report.Format = "directory"
		if err := analyzeDirectory(ctx, path, o, result, &selectedBytes, &selectedName); err != nil {
			return report, err
		}
	case strings.HasSuffix(strings.ToLower(path), ".class"):
		report.Format = "class"
		data, err := os.ReadFile(path)
		if err != nil {
			return report, err
		}
		class, err := parseClassBytes(data)
		if err != nil {
			return report, err
		}
		if o.Class != "" && !classMatches(class, o.Class) {
			return report, fmt.Errorf("class %q not found in %s", o.Class, path)
		}
		result.Classes = append(result.Classes, convertClass(class))
		result.TotalClasses = 1
		selectedBytes = data
		selectedName = displayName(class.GetClassName())
	default:
		report.Format = "jar"
		if err := analyzeArchive(ctx, path, o, report, result, &selectedBytes, &selectedName); err != nil {
			return report, err
		}
	}

	if o.Source {
		if len(selectedBytes) == 0 {
			return report, fmt.Errorf("--source needs one selected class; pass --class NAME")
		}
		source, err := javajive.Decompile(selectedBytes)
		if err != nil {
			return report, fmt.Errorf("decompile %s: %w", selectedName, err)
		}
		result.Source = source
		result.SourceClass = selectedName
	}

	report.Java = result
	report.Stats = &schema.Stats{
		ClassesTotal: result.TotalClasses,
		ElapsedMS:    time.Since(started).Milliseconds(),
	}
	return report, nil
}

func analyzeArchive(ctx context.Context, path string, o Options, report *schema.Report, result *schema.JavaResult, selectedBytes *[]byte, selectedName *string) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer reader.Close()

	entries := make([]*zip.File, 0, len(reader.File))
	total := 0
	for _, file := range reader.File {
		if !isClassEntry(file.Name) {
			continue
		}
		total++
		entries = append(entries, file)
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	result.TotalClasses = total
	if total == 0 {
		return fmt.Errorf("%s contains no .class entries", path)
	}

	const maxSkippedDiagnostics = 10
	limit := o.maxClasses()
	matched := 0
	skipped := 0
	var firstSkipErr error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if o.Class != "" && !entryMatches(entry.Name, o.Class) {
			continue
		}
		if limit > 0 && len(result.Classes) >= limit {
			break
		}
		data, err := readZipEntry(entry)
		if err != nil {
			return fmt.Errorf("read %s: %w", entry.Name, err)
		}
		class, err := parseClassBytes(data)
		if err != nil {
			// When a specific class was requested, fail directly with the parse error.
			// When listing an archive, skip malformed/obfuscated entries (such as
			// non-standard type_path metadata) and record warning diagnostics so
			// valid classes in the archive remain inspectable.
			if o.Class != "" {
				return fmt.Errorf("parse %s: %w", entry.Name, err)
			}
			skipped++
			if firstSkipErr == nil {
				firstSkipErr = fmt.Errorf("parse %s: %w", entry.Name, err)
			}
			if report != nil {
				report.Partial = true
				if skipped <= maxSkippedDiagnostics {
					report.AddDiagnostic("warning", "java_class_parse_skipped",
						fmt.Sprintf("skipped %s: %v", entry.Name, err))
				}
			}
			continue
		}
		result.Classes = append(result.Classes, convertClass(class))
		if o.Class != "" {
			matched++
			*selectedBytes = data
			*selectedName = displayName(class.GetClassName())
			if o.Source {
				break
			}
		}
	}
	if skipped > maxSkippedDiagnostics && report != nil {
		report.AddDiagnostic("warning", "java_class_parse_skipped_summary",
			fmt.Sprintf("skipped %d additional malformed .class entries (%d total skipped)", skipped-maxSkippedDiagnostics, skipped))
	}
	if o.Class != "" && matched == 0 {
		return fmt.Errorf("class %q not found in %s", o.Class, path)
	}
	if o.Class == "" && len(result.Classes) == 0 && firstSkipErr != nil {
		return firstSkipErr
	}
	return nil
}

func analyzeDirectory(ctx context.Context, root string, o Options, result *schema.JavaResult, selectedBytes *[]byte, selectedName *string) error {
	limit := o.maxClasses()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			if name == ".git" || name == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(entry.Name())
		if !strings.HasSuffix(name, ".class") && !strings.HasSuffix(name, ".jar") {
			return nil
		}
		if limit > 0 && len(result.Classes) >= limit {
			return fs.SkipAll
		}
		if strings.HasSuffix(name, ".jar") {
			// A nested archive is listed through its own class entries.
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		class, parseErr := parseClassBytes(data)
		if parseErr != nil {
			return nil
		}
		if o.Class != "" && !classMatches(class, o.Class) {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if class.GetClassName() == "" {
			class.SetSourceFileName(filepath.Base(rel))
		}
		result.TotalClasses++
		result.Classes = append(result.Classes, convertClass(class))
		if o.Class != "" {
			*selectedBytes = data
			*selectedName = displayName(class.GetClassName())
		}
		return nil
	})
	if err != nil {
		return err
	}
	if o.Class != "" && len(result.Classes) == 0 {
		return fmt.Errorf("class %q not found under %s", o.Class, root)
	}
	return nil
}

func countDirectory(root string) (classes, jars int, err error) {
	entries := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		entries++
		if entries > 5000 {
			return fs.SkipAll
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(entry.Name())
		switch {
		case strings.HasSuffix(name, ".class"):
			classes++
		case strings.HasSuffix(name, ".jar"), strings.HasSuffix(name, ".war"):
			jars++
		}
		return nil
	})
	return classes, jars, err
}

func parseClassFile(path string) (*javajive.ClassObject, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseClassBytes(data)
}

func parseClassBytes(data []byte) (*javajive.ClassObject, error) {
	class, err := javajive.ParseClass(data)
	if err != nil {
		return nil, err
	}
	// Parse fills the raw constant-pool indexes. The public helper resolves
	// names, descriptors and access flags; the decompiler calls it internally,
	// so listing must call it too.
	classparser.AddVerboseAndType(class, class)
	return class, nil
}

func readZipEntry(entry *zip.File) ([]byte, error) {
	file, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, 64<<20))
}

func isClassEntry(name string) bool {
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".class") {
		return false
	}
	if strings.HasPrefix(lower, "meta-inf/versions/") {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(lower), ".class")
	return base != "module-info"
}

func normalizeClass(name string) string {
	return strings.ReplaceAll(strings.TrimSuffix(name, ".class"), "/", ".")
}

func displayName(internal string) string {
	return normalizeClass(internal)
}

func classMatches(class *javajive.ClassObject, want string) bool {
	got := normalizeClass(class.GetClassName())
	want = normalizeClass(want)
	return got == want || got == want+".class" || strings.HasSuffix(got, "."+want)
}

func entryMatches(entry, want string) bool {
	got := normalizeClass(entry)
	want = normalizeClass(want)
	return got == want || strings.HasSuffix(got, "."+want)
}

func convertClass(class *javajive.ClassObject) schema.JavaClass {
	if class == nil {
		return schema.JavaClass{}
	}
	return schema.JavaClass{
		ID:           "class:" + class.GetClassName(),
		Name:         displayName(class.GetClassName()),
		InternalName: class.GetClassName(),
		Super:        displayName(class.GetSupperClassName()),
		Interfaces:   interfaceNames(class),
		AccessFlags:  append([]string(nil), class.AccessFlagsVerbose...),
		Major:        int(class.MajorVersion),
		Minor:        int(class.MinorVersion),
		Fields:       convertMembers(class.Fields),
		Methods:      convertMembers(class.Methods),
		FieldCount:   len(class.Fields),
		MethodCount:  len(class.Methods),
		SourceFile:   sourceFile(class),
	}
}

func interfaceNames(class *javajive.ClassObject) []string {
	names := class.GetInterfacesName()
	if len(names) == 0 {
		return nil
	}
	result := make([]string, 0, len(names))
	for _, name := range names {
		result = append(result, displayName(name))
	}
	return result
}

func convertMembers(members []*classparser.MemberInfo) []schema.JavaMember {
	if len(members) == 0 {
		return nil
	}
	result := make([]schema.JavaMember, 0, len(members))
	for _, member := range members {
		result = append(result, schema.JavaMember{
			Name:        member.NameIndexVerbose,
			Descriptor:  member.DescriptorIndexVerbose,
			Type:        member.Type,
			AccessFlags: append([]string(nil), member.AccessFlagsVerbose...),
		})
	}
	return result
}

func sourceFile(class *javajive.ClassObject) string {
	for _, attribute := range class.Attributes {
		if source, ok := attribute.(*classparser.SourceFileAttribute); ok {
			return source.SourceFileIndexVerbose
		}
	}
	return ""
}
