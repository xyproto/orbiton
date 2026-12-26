package slay

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// SourceExts are the recognized C/C++ and Brim source file extensions.
var SourceExts = []string{".cpp", ".cc", ".cxx", ".c", ".b"}

// localIncludePaths are relative paths searched for project headers.
var localIncludePaths = []string{".", "include", "Include", "..", "../include", "../Include", "common", "Common", "../common", "../Common"}

// localCommonPaths are relative paths searched for shared source files.
var localCommonPaths = []string{"common", "Common", "../common", "../Common"}

// stdHeaders that should be skipped during dependency discovery.
var stdHeaders = map[string]bool{
	"assert.h": true, "complex.h": true, "ctype.h": true, "errno.h": true,
	"fenv.h": true, "float.h": true, "inttypes.h": true, "iso646.h": true,
	"limits.h": true, "locale.h": true, "math.h": true, "setjmp.h": true,
	"signal.h": true, "stdalign.h": true, "stdarg.h": true, "stdatomic.h": true,
	"stdbool.h": true, "stddef.h": true, "stdint.h": true, "stdio.h": true,
	"stdlib.h": true, "stdnoreturn.h": true, "string.h": true, "tgmath.h": true,
	"threads.h": true, "time.h": true, "uchar.h": true, "wchar.h": true,
	"wctype.h": true, "cstdlib": true, "csignal": true, "csetjmp": true,
	"cstdarg": true, "typeinfo": true, "typeindex": true, "type_traits": true,
	"bitset": true, "functional": true, "utility": true, "ctime": true,
	"chrono": true, "cstddef": true, "initializer_list": true, "tuple": true,
	"any": true, "optional": true, "variant": true, "new": true,
	"memory": true, "scoped_allocator": true, "memory_resource": true,
	"climits": true, "cfloat": true, "cstring": true, "cctype": true,
	"cstdint": true, "cinttypes": true, "limits": true, "exception": true,
	"stdexcept": true, "cassert": true, "system_error": true, "cerrno": true,
	"array": true, "vector": true, "deque": true, "list": true,
	"forward_list": true, "set": true, "map": true, "unordered_set": true,
	"unordered_map": true, "stack": true, "queue": true, "algorithm": true,
	"execution": true, "iterator": true, "cmath": true, "complex": true,
	"valarray": true, "random": true, "numeric": true, "ratio": true,
	"cfenv": true, "iosfwd": true, "ios": true, "istream": true,
	"ostream": true, "iostream": true, "fstream": true, "sstream": true,
	"iomanip": true, "streambuf": true, "cstdio": true, "locale": true,
	"clocale": true, "regex": true, "atomic": true, "thread": true,
	"mutex": true, "shared_mutex": true, "future": true,
	"condition_variable": true, "filesystem": true, "compare": true,
	"charconv": true, "syncstream": true, "strstream": true, "codecvt": true,
	"string": true, "windows.h": true, "format": true, "version": true,
	"source_location": true, "span": true, "ranges": true, "bit": true,
	"numbers": true, "stop_token": true, "semaphore": true, "latch": true,
	"barrier": true, "concepts": true, "coroutine": true, "stacktrace": true,
	"dlfcn.h": true, "pthread.h": true, "glibc": true,
}

// winAPIConst describes a Windows API constant that may be missing from
// older mingw-w64 headers. Version is the minimum _WIN32_WINNT value,
// and Value (if non-empty) is the constant's actual value, used as a
// fallback -D define for toolchains that lack the definition entirely.
type winAPIConst struct {
	Value   string // e.g. "0x0004"; empty for function identifiers (no fallback needed)
	Version int
}

// winAPIConstants maps Windows API identifiers to their version requirement
// and fallback values for cross-compilation with older mingw-w64.
var winAPIConstants = map[string]winAPIConst{
	// 0x0600 - Windows Vista / Server 2008
	"ENABLE_VIRTUAL_TERMINAL_PROCESSING": {Version: 0x0600, Value: "0x0004"},
	"DISABLE_NEWLINE_AUTO_RETURN":        {Version: 0x0600, Value: "0x0008"},
	"ENABLE_VIRTUAL_TERMINAL_INPUT":      {Version: 0x0600, Value: "0x0200"},
	"GetTickCount64":                     {Version: 0x0600},
	"InitializeCriticalSectionEx":        {Version: 0x0600},
	"INIT_ONCE":                          {Version: 0x0600},
	"InitOnceExecuteOnce":                {Version: 0x0600},
	"CreateSymbolicLink":                 {Version: 0x0600},
	"CONDITION_VARIABLE":                 {Version: 0x0600},
	"InitializeConditionVariable":        {Version: 0x0600},
	"SleepConditionVariableCS":           {Version: 0x0600},
	"WakeConditionVariable":              {Version: 0x0600},
	"WakeAllConditionVariable":           {Version: 0x0600},
	"SRWLOCK":                            {Version: 0x0600},
	"InitializeSRWLock":                  {Version: 0x0600},
	"AcquireSRWLockExclusive":            {Version: 0x0600},
	"ReleaseSRWLockExclusive":            {Version: 0x0600},
	"AcquireSRWLockShared":               {Version: 0x0600},
	"ReleaseSRWLockShared":               {Version: 0x0600},
	// 0x0601 - Windows 7
	"SetProcessDPIAware":          {Version: 0x0601},
	"GetCurrentProcessorNumberEx": {Version: 0x0601},
	"QueryUnbiasedInterruptTime":  {Version: 0x0601},
	"TryAcquireSRWLockExclusive":  {Version: 0x0601},
	"TryAcquireSRWLockShared":     {Version: 0x0601},
	// 0x0602 - Windows 8
	"GetSystemTimePreciseAsFileTime": {Version: 0x0602},
	// 0x0A00 - Windows 10
	"CreatePseudoConsole":           {Version: 0x0A00},
	"ClosePseudoConsole":            {Version: 0x0A00},
	"GetDpiForWindow":               {Version: 0x0A00},
	"GetDpiForSystem":               {Version: 0x0A00},
	"SetProcessDpiAwarenessContext": {Version: 0x0A00},
	"DPI_AWARENESS_CONTEXT":         {Version: 0x0A00},
}

// winAPIResult holds the results of scanning source files for Windows API usage.
type winAPIResult struct {
	FallbackDefines []string // -D flags for constants that may be missing from older mingw
	MinVersion      int      // highest _WIN32_WINNT value needed (0 if none)
}

// detectWinAPI scans source files for Windows API identifiers and returns the
// minimum _WIN32_WINNT value needed plus fallback defines for constants that
// may be absent from older mingw-w64 headers.
func detectWinAPI(sources []string) winAPIResult {
	var result winAPIResult
	for _, src := range sources {
		if src == "" {
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		content := string(data)
		for ident, info := range winAPIConstants {
			if !strings.Contains(content, ident) {
				continue
			}
			if info.Version > result.MinVersion {
				result.MinVersion = info.Version
			}
			if info.Value != "" {
				result.FallbackDefines = appendUnique(result.FallbackDefines,
					fmt.Sprintf("-D%s=%s", ident, info.Value))
			}
		}
	}
	return result
}

// detectMinWinVersion scans source files for Windows API identifiers and
// returns the highest _WIN32_WINNT value needed (e.g. 0x0600 for Vista).
// Returns 0 if no version-gated APIs are detected.
func detectMinWinVersion(sources []string) int {
	return detectWinAPI(sources).MinVersion
}

// Project holds all detected project information.
type Project struct {
	MainSource        string
	DepSources        []string
	ExtraMains        []string // other sources in the project that contain main(), built as separate executables
	TestSources       []string
	Includes          []string // external includes from source files
	BoostLibs         []string
	IsC               bool // true if main source is a .c or .b file (Brim is a dialect of C)
	IsBrim            bool
	HasOpenMP         bool
	HasBoost          bool
	HasQt6            bool
	HasMathLib        bool
	HasFS             bool
	HasExperimentalFS bool // detected from #include <experimental/filesystem>
	HasThreads        bool
	HasWin16          bool
	HasWin64          bool   // detected from #include <windows.h>
	HasWatcom         bool   // detected from #include <i86.h>
	HasGBA            bool   // detected from #include <tonc.h> or <gba.h>
	CC65Target        string // c64, c128, vic20 or nes for cc65, or snes for 65816 assembly built with ca65
	Z88DKTarget       string // zx for z88dk
	HasSNES           bool
	HasChip8          bool // an Octo (.8o) source file and no C or C++ sources
	HasGLFWVulkan     bool // detected from #define GLFW_INCLUDE_VULKAN
	HasDlopen         bool // detected from #include <dlfcn.h>
	GtkVersion        int
}

// detectProject scans the current directory to detect the project layout.
func detectProject() Project {
	var p Project
	p.TestSources = getTestSources()
	p.MainSource = GetMainSourceFile(p.TestSources)
	p.DepSources = getDepSources(p.MainSource, p.TestSources)
	p.ExtraMains = getExtraMains(p.MainSource, p.TestSources)
	if strings.HasSuffix(p.MainSource, ".c") {
		p.IsC = true
	}
	if strings.HasSuffix(p.MainSource, ".b") {
		p.IsC = true
		p.IsBrim = true
	}
	if p.MainSource == "" {
		if srcs, target := assemblyProject(); target != "" {
			p.MainSource = srcs[0]
			p.DepSources = srcs[1:]
			p.CC65Target = target
		}
	}
	if p.MainSource == "" {
		if src := chip8Source(); src != "" {
			p.MainSource = src
			p.HasChip8 = true
		}
	}

	// Resolve common/ sources from includes (iteratively)
	p.resolveCommonDeps()

	// Final deduplication
	p.DepSources = uniqueStrings(p.DepSources)
	p.TestSources = uniqueStrings(p.TestSources)

	if p.MainSource != "" {
		p.DepSources = slices.DeleteFunc(p.DepSources, func(src string) bool { return !buildsWith(p.IsBrim, src) })
		p.ExtraMains = slices.DeleteFunc(p.ExtraMains, func(src string) bool { return !buildsWith(p.IsBrim, src) })
		p.TestSources = slices.DeleteFunc(p.TestSources, func(src string) bool { return !buildsWith(p.IsBrim, src) })
	}

	allSources := []string{}
	if p.MainSource != "" {
		allSources = append(allSources, p.MainSource)
	}
	allSources = append(allSources, p.ExtraMains...)
	allSources = append(allSources, p.DepSources...)
	allSources = append(allSources, p.TestSources...)

	// Scan all source files and project headers for special flags
	allFiles := slices.Concat(allSources, localHeaderPaths(allSources))
	for _, filename := range allFiles {
		scanSourceForFlags(filename, &p)
	}

	if !p.HasWatcom {
		for _, mf := range []string{"Makefile", "makefile", "GNUmakefile"} {
			data, err := os.ReadFile(mf)
			if err != nil {
				continue
			}
			s := string(data)
			if strings.Contains(s, "wcl") || strings.Contains(s, "WATCOM") {
				p.HasWatcom = true
				break
			}
			if makefileUsesGBA(s) {
				p.HasGBA = true
				break
			}
			if target := makefileZ88DKTarget(s); target != "" {
				p.Z88DKTarget = target
				break
			}
			if target := makefileCC65Target(s); target != "" {
				if p.CC65Target == "" {
					p.CC65Target = target
				}
				break
			}
			if makefileUsesSNES(s) {
				p.HasSNES = true
				break
			}
		}
	}

	if p.HasWatcom && p.HasWin64 {
		p.HasWin16 = true
		p.HasWin64 = false
	}

	// Verify HasWin64 using the C preprocessor: if windows.h is only
	// included inside #ifdef _WIN32 guards, it won't survive preprocessing
	// on non-Windows hosts, so we should not treat this as a win64 project.
	if p.HasWin64 {
		p.HasWin64 = verifyWin64WithPreprocessor(allSources)
	}

	// Collect external includes from all sources and project headers
	p.Includes = collectExternalIncludes(allFiles, p.HasWin64 || p.HasWin16)
	if slices.Contains(p.Includes, "gtk/gtk.h") || slices.Contains(p.Includes, "vte/vte.h") {
		p.GtkVersion = detectGtkVersion(allFiles)
	}

	return p
}

func scanSourceForFlags(filename string, p *Project) {
	f, err := os.Open(filename)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		if strings.Contains(line, "#pragma omp") {
			p.HasOpenMP = true
		}
		if strings.Contains(line, "#include <boost/") {
			p.HasBoost = true
			// Try to detect boost library name from the include path
			// e.g. #include <boost/filesystem.hpp> -> boost_filesystem
			if _, after, ok := strings.Cut(line, "<boost/"); ok {
				rest := after
				if end := strings.IndexAny(rest, "./>"); end >= 0 {
					libName := "boost_" + rest[:end]
					p.BoostLibs = appendUnique(p.BoostLibs, libName)
				}
			}
		}
		if strings.Contains(line, "#include <QApplication") {
			p.HasQt6 = true
		}
		if strings.Contains(line, "#include <filesystem>") {
			p.HasFS = true
		}
		if strings.Contains(line, "#include <experimental/filesystem>") {
			p.HasExperimentalFS = true
		}
		if trimmed == "#include <cmath>" || trimmed == `#include "math.h"` || trimmed == "#include <math.h>" {
			p.HasMathLib = true
		}
		if trimmed == "#include <thread>" || trimmed == "#include <pthread.h>" ||
			trimmed == "#include <mutex>" || trimmed == "#include <future>" ||
			trimmed == "#include <condition_variable>" || trimmed == "#include <shared_mutex>" {
			p.HasThreads = true
		}
		if trimmed == "#include <dlfcn.h>" {
			p.HasDlopen = true
		}
		if strings.Contains(line, "#include <i86.h>") {
			p.HasWatcom = true
		}
		if isGBAInclude(line) {
			p.HasGBA = true
		}
		if target := cc65IncludeTarget(line); target != "" && (p.CC65Target == "" || p.CC65Target == "c64") {
			p.CC65Target = target
		}
		if isSNESInclude(line) {
			p.HasSNES = true
		}
		if target := z88dkIncludeTarget(line); target != "" {
			p.Z88DKTarget = target
		}
		// Detect win64 from includes
		for _, wh := range []string{`#include <windows.h>`, `#include "windows.h"`, `#include<windows.h>`} {
			if strings.Contains(line, wh) {
				p.HasWin64 = true
				break
			}
		}
		if strings.Contains(line, "#define GLFW_INCLUDE_VULKAN") {
			p.HasGLFWVulkan = true
		}
	}
}

// verifyWin64WithPreprocessor checks if windows.h actually survives
// C preprocessing (i.e., is not guarded by #ifdef _WIN32 or similar).
// If the preprocessor is unavailable, the naive scan result is kept.
func verifyWin64WithPreprocessor(sources []string) bool {
	preprocessorWorked := false
	for _, src := range sources {
		if src == "" {
			continue
		}
		lines := cppPreprocessIncludes(src)
		if lines == nil {
			continue
		}
		preprocessorWorked = true
		if slices.Contains(lines, "windows.h") {
			return true
		}
	}
	if !preprocessorWorked {
		// Preprocessor unavailable; keep naive scan result
		return true
	}
	return false
}

// getTestSources returns all test source files.
func getTestSources() []string {
	var tests []string
	searchDirs := append([]string{"."}, localCommonPaths...)
	for _, dir := range searchDirs {
		for _, ext := range SourceExts {
			matches, _ := filepath.Glob(filepath.Join(dir, "*_test"+ext))
			tests = append(tests, matches...)
		}
		for _, ext := range SourceExts {
			name := filepath.Join(dir, "test"+ext)
			if fileExists(name) {
				tests = append(tests, name)
				break
			}
		}
	}
	return uniqueStrings(tests)
}

// GetMainSourceFile finds the main C/C++ source file in the current directory.
func GetMainSourceFile(testSrcs []string) string {
	// Check for explicit main.* files
	for _, ext := range SourceExts {
		name := "main" + ext
		if fileExists(name) {
			return name
		}
	}

	testMap := toSet(testSrcs)
	var allSrcs []string
	for _, ext := range SourceExts {
		matches, _ := filepath.Glob("*" + ext)
		for _, m := range matches {
			if !testMap[m] && !isTestFile(m) {
				allSrcs = append(allSrcs, m)
			}
		}
	}

	if len(allSrcs) == 0 {
		// Fallback: check src/ subdirectory
		for _, ext := range SourceExts {
			name := filepath.Join("src", "main"+ext)
			if fileExists(name) {
				return name
			}
		}
		for _, ext := range SourceExts {
			matches, _ := filepath.Glob(filepath.Join("src", "*"+ext))
			for _, m := range matches {
				if !isTestFile(m) {
					allSrcs = append(allSrcs, m)
				}
			}
		}
		if len(allSrcs) == 0 {
			return ""
		}
	}
	if len(allSrcs) == 1 {
		if containsMain(allSrcs[0]) {
			return allSrcs[0]
		}
		return ""
	}

	// Multiple candidates: pick the one containing main(
	for _, src := range allSrcs {
		if containsMain(src) {
			return src
		}
	}
	return ""
}

// getDepSources returns non-main, non-test source files. Sources that
// themselves contain main( are excluded, since each main is built as its own
// executable (see ExtraMains), not as a dependency of another one.
func getDepSources(mainSrc string, testSrcs []string) []string {
	testMap := toSet(testSrcs)
	var deps []string
	for _, ext := range SourceExts {
		matches, _ := filepath.Glob("*" + ext)
		for _, m := range matches {
			if m != mainSrc && !testMap[m] && !isTestFile(m) && !containsMain(m) {
				deps = append(deps, m)
			}
		}
	}
	// Also include common/ sources (excluding test files)
	for _, cp := range localCommonPaths {
		for _, ext := range SourceExts {
			matches, _ := filepath.Glob(filepath.Join(cp, "*"+ext))
			for _, m := range matches {
				if !isTestFile(m) && !containsMain(m) {
					deps = append(deps, m)
				}
			}
		}
	}
	return uniqueStrings(deps)
}

// getExtraMains returns the sources, apart from the main source, that contain
// their own main( function. Each of them is built as a separate executable,
// named after the source file, linking the same dependency sources.
func getExtraMains(mainSrc string, testSrcs []string) []string {
	if mainSrc == "" {
		return nil
	}
	testMap := toSet(testSrcs)
	var mains []string
	for _, ext := range SourceExts {
		matches, _ := filepath.Glob("*" + ext)
		for _, m := range matches {
			if m != mainSrc && !testMap[m] && !isTestFile(m) && containsMain(m) {
				mains = append(mains, m)
			}
		}
	}
	return uniqueStrings(mains)
}

func buildsWith(brim bool, src string) bool {
	switch filepath.Ext(src) {
	case ".b":
		return brim
	case ".c":
		return true
	default:
		return !brim
	}
}

// isTestFile returns true if the filename matches *_test.* or test.* patterns.
func isTestFile(path string) bool {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	return strings.HasSuffix(name, "_test") || name == "test"
}

// containsMain checks if a source file contains a main function.
func containsMain(filename string) bool {
	data, err := os.ReadFile(filename)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		// Skip single-line comments
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.Contains(line, " main(") || strings.HasPrefix(trimmed, "main(") ||
			strings.Contains(line, " SDL_main(") || strings.HasPrefix(trimmed, "SDL_main(") ||
			strings.Contains(line, " main (") || strings.HasPrefix(trimmed, "main (") {
			return true
		}
	}
	return false
}

// collectExternalIncludes parses source files for #include <...> directives
// and returns those that are not standard library or local headers.
// It first tries CPP preprocessing to resolve conditional includes,
// then falls back to direct text scanning.
func collectExternalIncludes(sourceFiles []string, win64 bool) []string {
	seen := make(map[string]bool)
	var result []string

	for _, sf := range sourceFiles {
		if sf == "" {
			continue
		}
		lines := cppPreprocessIncludes(sf)
		if lines == nil {
			// Fallback: scan directly
			lines = directScanIncludes(sf)
		}
		for _, inc := range lines {
			if stdHeaders[inc] || strings.HasPrefix(inc, "experimental/") {
				continue
			}
			if win64 && win64SkipHeaders[inc] {
				continue
			}
			if isLocalInclude(inc) {
				continue
			}
			if !seen[inc] {
				seen[inc] = true
				result = append(result, inc)
			}
		}
	}
	return result
}

// cppPreprocessIncludes runs the C preprocessor on a source file to resolve
// conditional includes, then extracts #include directives.
func cppPreprocessIncludes(filename string) []string {
	// Use the same trick as build.py: replace #include with a marker before cpp,
	// then restore after preprocessing to get the includes that survive conditionals.
	marker := "@@@@@"
	cmd := fmt.Sprintf(
		"LC_CTYPE=C LANG=C sed 's/^#include/%sinclude/g' < %q | cpp -E -P -w -pipe 2>/dev/null | sed 's/^%sinclude/#include/g'",
		marker, filename, marker)
	out, err := exec.Command("sh", "-c", cmd).Output()
	if err != nil {
		return nil
	}
	var includes []string
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#include") {
			continue
		}
		inc := ""
		if idx := strings.Index(line, "<"); idx >= 0 {
			if end := strings.Index(line[idx:], ">"); end >= 0 {
				inc = line[idx+1 : idx+end]
			}
		} else if strings.Count(line, "\"") >= 2 {
			parts := strings.SplitN(line, "\"", 3)
			if len(parts) >= 2 {
				inc = parts[1]
			}
		}
		if inc != "" {
			includes = append(includes, inc)
		}
	}
	return includes
}

// directScanIncludes scans a file directly for #include <...> directives.
func directScanIncludes(filename string) []string {
	f, err := os.Open(filename)
	if err != nil {
		return nil
	}
	defer f.Close()
	var includes []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "#include") {
			continue
		}
		if idx := strings.Index(line, "<"); idx >= 0 {
			if end := strings.Index(line[idx:], ">"); end >= 0 {
				includes = append(includes, line[idx+1:idx+end])
			}
		}
	}
	return includes
}

// isLocalInclude checks if the include refers to a local project file.
func isLocalInclude(inc string) bool {
	for _, lp := range localIncludePaths {
		if fileExists(filepath.Join(lp, inc)) {
			return true
		}
	}
	return false
}

// resolveCommonDeps iteratively finds source files in common/ that correspond
// to included headers. Repeats until no new deps are discovered.
func (p *Project) resolveCommonDeps() {
	if p.MainSource == "" {
		return
	}
	for {
		allFiles := append([]string{p.MainSource}, p.DepSources...)
		allIncludes := collectLocalIncludes(allFiles)
		existingDeps := toSet(p.DepSources)
		foundNew := false

		for _, inc := range allIncludes {
			base := strings.TrimSuffix(inc, filepath.Ext(inc))
			for _, cp := range localCommonPaths {
				for _, ext := range SourceExts {
					candidate := filepath.Join(cp, base+ext)
					if fileExists(candidate) {
						key := normalizePath(candidate)
						if !existingDeps[key] {
							p.DepSources = append(p.DepSources, candidate)
							existingDeps[key] = true
							foundNew = true
						}
					}
				}
			}
		}
		if !foundNew {
			break
		}
	}
}

// localHeaderPaths resolves the local includes of the given files to existing
// header paths, so that project headers can be scanned as well.
func localHeaderPaths(files []string) []string {
	var result []string
	for _, inc := range collectLocalIncludes(files) {
		for _, lp := range localIncludePaths {
			headerPath := filepath.Join(lp, inc)
			if fileExists(headerPath) {
				result = append(result, headerPath)
				break
			}
		}
	}
	return uniqueStrings(result)
}

// collectLocalIncludes extracts #include "..." from source files and their included headers.
// Angle bracket includes that resolve to a project header are also included.
func collectLocalIncludes(files []string) []string {
	seen := make(map[string]bool)
	var result []string
	examined := make(map[string]bool)

	// Iteratively discover local includes from source and header files
	queue := make([]string, len(files))
	copy(queue, files)

	for len(queue) > 0 {
		sf := queue[0]
		queue = queue[1:]
		if sf == "" || examined[strings.ToLower(sf)] {
			continue
		}
		examined[strings.ToLower(sf)] = true

		f, err := os.Open(sf)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			inc := ""
			if strings.HasPrefix(line, "#include \"") {
				parts := strings.SplitN(line, "\"", 3)
				if len(parts) >= 2 {
					inc = parts[1]
				}
			} else if strings.HasPrefix(line, "#include <") {
				// Project headers are sometimes included with angle brackets
				if end := strings.Index(line, ">"); end > 10 {
					if candidate := line[10:end]; isLocalInclude(candidate) {
						inc = candidate
					}
				}
			}
			if inc == "" || seen[inc] {
				continue
			}
			seen[inc] = true
			result = append(result, inc)
			// Also scan the included header itself
			for _, lp := range localIncludePaths {
				headerPath := filepath.Join(lp, inc)
				if fileExists(headerPath) {
					queue = append(queue, headerPath)
					break
				}
			}
		}
		f.Close()
	}
	return result
}

// executableName returns the name for the output executable.
func executableName() string {
	dir, err := os.Getwd()
	if err != nil {
		return "main"
	}
	name := filepath.Base(dir)
	if name == "src" {
		return "main"
	}
	return name
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// libExists checks whether a shared library with the given name is available
// in standard system library directories. Checks both .so (Linux/BSD) and
// .dylib (macOS) extensions across common paths for Arch, Fedora, Debian,
// Homebrew, and BSD systems.
func libExists(name string) bool {
	dirs := []string{
		"/usr/lib",                   // Arch, generic
		"/usr/lib64",                 // Fedora, RHEL
		"/usr/lib/x86_64-linux-gnu",  // Debian/Ubuntu amd64
		"/usr/lib/aarch64-linux-gnu", // Debian/Ubuntu arm64
		"/usr/local/lib",             // FreeBSD, Homebrew (Intel Mac)
		"/opt/homebrew/lib",          // Homebrew (Apple Silicon)
		"/usr/pkg/lib",               // NetBSD pkgsrc
	}
	for _, dir := range dirs {
		if fileExists(filepath.Join(dir, "lib"+name+".so")) {
			return true
		}
		if fileExists(filepath.Join(dir, "lib"+name+".dylib")) {
			return true
		}
	}
	return false
}

func toSet(strs []string) map[string]bool {
	m := make(map[string]bool)
	for _, s := range strs {
		m[normalizePath(s)] = true
	}
	return m
}

func uniqueStrings(strs []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, s := range strs {
		norm := normalizePath(s)
		if !seen[norm] {
			seen[norm] = true
			result = append(result, filepath.Clean(s))
		}
	}
	return result
}

// dedupStrings removes duplicates from a list of plain strings, preserving
// order and the exact value of each string. Unlike uniqueStrings, it does not
// treat the values as file system paths, so it neither rewrites separators via
// filepath.Clean nor case-folds on case-insensitive platforms. Use it for
// header names, package names and other non-path tokens.
func dedupStrings(strs []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, s := range strs {
		if !seen[s] {
			seen[s] = true
			result = append(result, s)
		}
	}
	return result
}
