package slay

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/xyproto/files"
)

// BuildOptions holds the configuration for a build.
type BuildOptions struct {
	InstallPrefix   string // If set, override dir defines with install paths
	Debug           bool
	Opt             bool
	Strict          bool
	Sloppy          bool
	Small           bool
	Tiny            bool
	Clang           bool
	Zap             bool
	Win64           bool
	Watcom          bool
	GBA             bool
	NoSanitizers    bool
	ProfileGenerate bool
	ProfileUse      bool
}

// BuildFlags holds the assembled compiler and linker flags.
type BuildFlags struct {
	Watcom         bool
	GBA            bool
	Compiler       string
	Std            string
	ContainerImage string // if set, compile via "docker run" or "podman run" with this image
	CFlags         []string
	LDFlags        []string
	Defines        []string
	IncPaths       []string
}

// assembleFlags creates the full set of build flags for a project.
func assembleFlags(proj Project, opts BuildOptions) BuildFlags {
	if opts.Watcom || proj.HasWatcom {
		return assembleWatcomFlags(proj, opts)
	}
	if opts.GBA || proj.HasGBA {
		return assembleGBAFlags(proj, opts)
	}
	if proj.IsBrim {
		return assembleBrimFlags(proj, opts)
	}
	// Determine if this is win64 (from options or detected from source)
	win64 := opts.Win64 || proj.HasWin64

	var bf BuildFlags

	// Find the compiler
	var compiler string
	if opts.Zap {
		if p, err := exec.LookPath("zapcc++"); err == nil {
			compiler = p
		}
	}
	if compiler == "" && win64 {
		compiler = findWin64Compiler(proj.IsC)
		if compiler == "" {
			hasDocker := files.WhichCached("docker") != ""
			hasPodman := files.WhichCached("podman") != ""
			// Fallback: use Docker with mingw image
			if hasDocker || hasPodman {
				containerImage := "jhasse/mingw:latest"
				if hasPodman {
					containerImage = "docker.io/jhasse/mingw:latest"
				}
				fmt.Fprintf(os.Stderr, "warning: x86_64-w64-mingw32-g++ not found, using container image: %s\n", containerImage)
				if proj.IsC {
					compiler = "x86_64-w64-mingw32-gcc"
				} else {
					compiler = "x86_64-w64-mingw32-g++"
				}
				bf.ContainerImage = containerImage
			} else {
				fmt.Fprintln(os.Stderr, "error: no mingw cross-compiler found for win64, and podman/docker is not available")
				fmt.Fprintln(os.Stderr, "Install x86_64-w64-mingw32-g++, podman or docker to cross-compile for Windows.")
				os.Exit(1)
			}
		}
	}
	if compiler == "" {
		compiler = findCompiler(opts.Clang, proj.IsC)
	}
	if compiler == "" {
		fmt.Fprintln(os.Stderr, "error: no C/C++ compiler found")
		fmt.Fprintf(os.Stderr, "  hint: %s\n", installHint("gcc"))
		os.Exit(1)
	}

	bf.Compiler = compiler

	// Determine standard
	if proj.IsC {
		if win64 {
			bf.Std = "c11"
		} else {
			bf.Std = bestCStdFlag(compiler)
		}
	} else if opts.Zap {
		bf.Std = "c++14"
	} else {
		bf.Std = bestStdFlag(compiler)
	}

	// Optimization flags
	if opts.Debug {
		bf.CFlags = append(bf.CFlags, "-O0", "-g", "-fno-omit-frame-pointer")
		// Add sanitizers unless disabled
		if !opts.NoSanitizers {
			bf.CFlags = append(bf.CFlags, "-fsanitize=address")
			bf.LDFlags = append(bf.LDFlags, "-fsanitize=address")
			// Only link the sanitizer statically if the static library is installed
			if !isDarwin() {
				if isCompilerClang(compiler) {
					bf.CFlags = append(bf.CFlags, "-static-libsan")
				} else if isCompilerGCC(compiler) && compilerHasLib(compiler, "libasan.a") {
					bf.CFlags = append(bf.CFlags, "-static-libasan")
				}
			}
		}
	} else if opts.Small {
		bf.CFlags = append(bf.CFlags, "-Os", "-ffunction-sections", "-fdata-sections")
		if isDarwin() {
			// macOS linker uses -dead_strip for dead code elimination; -gc-sections and -s are not supported
			bf.LDFlags = append(bf.LDFlags, "-Wl,-dead_strip")
		} else {
			bf.LDFlags = append(bf.LDFlags, "-Wl,-s", "-Wl,-gc-sections")
		}
		if opts.Tiny {
			// -fno-ident and -fomit-frame-pointer are safe on all platforms
			bf.CFlags = append(bf.CFlags, "-fno-ident", "-fomit-frame-pointer")
			if !proj.IsC {
				// -fno-rtti is only valid for C++/ObjC++, not for C
				bf.CFlags = append(bf.CFlags, "-fno-rtti")
			}
			if !isDarwin() {
				// -s strips symbols; -nostdlib removes the C runtime (not usable for
				// win64 cross-builds, which need the mingw runtime for stdio etc.)
				bf.CFlags = append(bf.CFlags, "-s")
				if !win64 {
					// -Wl,-z,norelro disables RELRO, an ELF security feature; not applicable to Windows PE/COFF
					bf.LDFlags = append(bf.LDFlags, "-Wl,-z,norelro")
				}
			}
		}
	} else if opts.Opt {
		if isEffectivelyClang(compiler) {
			// -Ofast is deprecated in clang 17+; use the equivalent flags instead
			bf.CFlags = append(bf.CFlags, "-O3", "-ffast-math", "-flto")
		} else {
			bf.CFlags = append(bf.CFlags, "-Ofast", "-flto")
		}
		bf.LDFlags = append(bf.LDFlags, "-flto")
	} else if proj.HasOpenMP {
		bf.CFlags = append(bf.CFlags, "-O3")
	} else {
		bf.CFlags = append(bf.CFlags, "-O2")
	}

	// Common flags
	bf.CFlags = append(bf.CFlags, "-pipe")
	if !opts.Small {
		bf.CFlags = append(bf.CFlags, "-fPIC")
	}

	// Linux hardening
	if isLinux() && !win64 && !opts.Sloppy && !opts.Zap && !opts.Small && !opts.Debug {
		bf.CFlags = append(bf.CFlags, "-fno-plt", "-fstack-protector-strong", "-fstack-clash-protection", "-fcf-protection")
		bf.Defines = append(bf.Defines, "-D_FORTIFY_SOURCE=2")
	}

	// Warning flags
	if opts.Sloppy {
		if !proj.IsC {
			bf.CFlags = append(bf.CFlags, "-fpermissive")
		}
		bf.CFlags = append(bf.CFlags, "-fms-extensions", "-w")
	} else {
		bf.CFlags = append(bf.CFlags, "-Wall", "-Wshadow", "-Wpedantic", "-Wfatal-errors", "-Wvla", "-Wignored-qualifiers")
		if opts.Strict {
			strictFlags := []string{"-Wextra", "-Wconversion", "-Wunused-function"}
			if !proj.IsC {
				strictFlags = append(strictFlags, "-Weffc++")
			}
			bf.CFlags = append(bf.CFlags, strictFlags...)
		} else {
			bf.CFlags = append(bf.CFlags, "-Wno-parentheses", "-Wno-overlength-strings")
		}
	}

	// Include paths
	for _, ip := range localIncludePaths {
		if fileExists(ip) {
			bf.IncPaths = appendUnique(bf.IncPaths, ip)
		}
	}

	// Directory defines
	bf.Defines = dirDefines()

	// C-specific defines
	if proj.IsC {
		bf.Defines = append(bf.Defines, platformCDefine)
	}

	// OpenMP
	if proj.HasOpenMP {
		bf.CFlags = append(bf.CFlags, "-fopenmp")
		bf.LDFlags = append(bf.LDFlags, "-fopenmp")
	}

	// Boost
	if proj.HasBoost {
		bf.CFlags = append(bf.CFlags, "-Wno-unknown-pragmas")
		bf.LDFlags = append(bf.LDFlags, "-pthread", "-lpthread")
		// Link boost libraries
		for _, lib := range proj.BoostLibs {
			bf.LDFlags = appendUnique(bf.LDFlags, "-l"+lib)
		}
		// boost_system must come last
		hasBoostLib := false
		for _, lib := range proj.BoostLibs {
			if strings.HasPrefix(lib, "boost_") {
				hasBoostLib = true
				break
			}
		}
		if hasBoostLib {
			// Check if boost_system is available
			out, err := exec.Command("sh", "-c", "ldconfig -p 2>/dev/null | grep boost_system").Output()
			if err == nil && strings.Contains(string(out), "boost_system") {
				bf.LDFlags = appendUnique(bf.LDFlags, "-lboost_system")
			} else if fileExists("/usr/lib/libboost_system.so") {
				bf.LDFlags = appendUnique(bf.LDFlags, "-lboost_system")
			}
		}
	}

	// Threads
	if proj.HasThreads {
		bf.LDFlags = appendUnique(bf.LDFlags, "-lpthread")
	}

	// dlopen
	if proj.HasDlopen {
		bf.LDFlags = appendUnique(bf.LDFlags, "-ldl")
	}

	// Math library
	if proj.HasMathLib {
		bf.LDFlags = appendUnique(bf.LDFlags, "-lm")
	}

	// Filesystem: <filesystem> only needs libstdc++fs for GCC < 9, but
	// <experimental/filesystem> always lives there
	if proj.HasExperimentalFS || (proj.HasFS && isCompilerGCC(compiler) && gccMajorVersion(compiler) < 9) {
		if compilerHasLib(compiler, "libstdc++fs.a") {
			bf.LDFlags = appendUnique(bf.LDFlags, "-lstdc++fs")
		}
	}

	// Qt6
	if proj.HasQt6 {
		qt6CFlags, qt6LDFlags := qt6Flags()
		for _, f := range qt6CFlags {
			bf.CFlags = appendUnique(bf.CFlags, f)
		}
		for _, f := range qt6LDFlags {
			bf.LDFlags = appendUnique(bf.LDFlags, f)
		}
	}

	// GLFW + Vulkan
	if proj.HasGLFWVulkan {
		bf.LDFlags = appendUnique(bf.LDFlags, "-lvulkan")
	}

	// Profile-guided optimization
	if opts.ProfileGenerate {
		if isEffectivelyClang(compiler) {
			bf.CFlags = append(bf.CFlags, "-fprofile-generate")
			bf.LDFlags = append(bf.LDFlags, "-fprofile-generate")
		} else if isCompilerGCC(compiler) {
			// -coverage and -fprofile-correction are GCC-specific
			bf.CFlags = append(bf.CFlags, "-coverage", "-fprofile-generate", "-fprofile-correction")
			bf.LDFlags = append(bf.LDFlags, "-coverage", "-fprofile-generate", "-fprofile-correction")
		}
	} else if opts.ProfileUse {
		if isEffectivelyClang(compiler) {
			bf.CFlags = append(bf.CFlags, "-fprofile-use")
			bf.LDFlags = append(bf.LDFlags, "-fprofile-use")
		} else if isCompilerGCC(compiler) {
			bf.CFlags = append(bf.CFlags, "-fprofile-use", "-fprofile-correction")
			bf.LDFlags = append(bf.LDFlags, "-fprofile-use", "-fprofile-correction")
		}
	} else {
		// Auto-detect profile data for non-rec builds
		gcdaFiles, _ := filepath.Glob("*.gcda")
		if len(gcdaFiles) > 0 {
			if isEffectivelyClang(compiler) {
				bf.CFlags = append(bf.CFlags, "-fprofile-use")
				bf.LDFlags = append(bf.LDFlags, "-fprofile-use")
			} else if isCompilerGCC(compiler) {
				bf.CFlags = append(bf.CFlags, "-fprofile-use", "-fprofile-correction")
				bf.LDFlags = append(bf.LDFlags, "-fprofile-use", "-fprofile-correction")
			}
		}
	}

	// Win64 specific flags
	if win64 {
		// Auto-detect the minimum Windows version and provide fallback
		// defines for constants that may be missing from older mingw-w64.
		allSources := []string{}
		if proj.MainSource != "" {
			allSources = append(allSources, proj.MainSource)
		}
		allSources = append(allSources, proj.DepSources...)
		winAPI := detectWinAPI(allSources)
		if winAPI.MinVersion > 0 {
			bf.Defines = append(bf.Defines, fmt.Sprintf("-D_WIN32_WINNT=0x%04X", winAPI.MinVersion))
		}
		bf.Defines = append(bf.Defines, winAPI.FallbackDefines...)
		bf.CFlags = append(bf.CFlags, "-Wno-unused-variable")
		if !proj.IsC {
			bf.CFlags = append(bf.CFlags, "-fms-extensions")
			bf.LDFlags = append(bf.LDFlags, "-mwindows", "-fms-extensions")
		}
		bf.LDFlags = appendUnique(bf.LDFlags, "-lm")
		// Check for mingw include dir
		mingwDir := "/usr/x86_64-w64-mingw32/include"
		if fileExists(mingwDir) {
			bf.IncPaths = appendUnique(bf.IncPaths, mingwDir)
		}
	}

	bf.addLibraryFlags(proj, win64)

	// Append CPPFLAGS and CFLAGS/CXXFLAGS from the environment last, so that
	// they can override the flags above. A user-given -std= wins outright.
	userFlags, userStd := userCompileFlags(proj.IsC)
	bf.CFlags = append(bf.CFlags, userFlags...)
	if userStd != "" {
		bf.Std = userStd
	}

	// Append user LDFLAGS from environment
	if userLDFlags := os.Getenv("LDFLAGS"); userLDFlags != "" {
		bf.LDFlags = append(bf.LDFlags, strings.Fields(userLDFlags)...)
	}

	// --as-needed (platform-specific: omitted on macOS, -zignore on Solaris)
	// Must come after all flags including user LDFLAGS so it covers everything.
	bf.LDFlags = prependAsNeededFlag(bf.LDFlags)

	return bf
}

// doBuild compiles the project.
func doBuild(opts BuildOptions) error {
	proj := detectProject()
	return doBuildWithDirOverrides(opts, proj)
}

// shouldDeferToMakefile reports whether the project should be built by its
// Makefile. Explicit cross-compilation targets and Brim projects are built
// with the native compiler paths instead, since Brim needs its own flags and
// library detection.
func shouldDeferToMakefile(proj Project, opts BuildOptions) bool {
	return !opts.Win64 && !opts.Watcom && !proj.HasWatcom && !proj.IsBrim
}

// doBuildWithDirOverrides compiles the project with optional install prefix overrides.
func doBuildWithDirOverrides(opts BuildOptions, proj Project) error {
	// Auto-detect win64 from source
	if proj.HasWin64 && !opts.Win64 {
		opts.Win64 = true
	}

	// Defer to a Makefile with a run: rule with file targets, when present.
	if shouldDeferToMakefile(proj, opts) {
		out, cmds, _, ok, buildErr := buildWithMakefile()
		if ok {
			for _, c := range cmds {
				fmt.Println(c)
			}
			os.Stdout.Write(out)
			return buildErr
		}
	}

	if proj.MainSource == "" && len(proj.TestSources) == 0 {
		return fmt.Errorf("no source files found")
	}

	if proj.MainSource == "" {
		fmt.Println("No main source file found, nothing to build")
		return nil
	}

	exe := executableName()
	if proj.HasChip8 {
		out, cmds, err := buildChip8(proj.MainSource, exe+".ch8")
		for _, c := range cmds {
			fmt.Println(c)
		}
		os.Stdout.Write(out)
		return err
	}
	if proj.Z88DKTarget != "" || proj.CC65Target != "" || proj.HasSNES {
		srcs := append([]string{proj.MainSource}, proj.DepSources...)
		var out []byte
		var cmds []string
		var err error
		if proj.Z88DKTarget != "" {
			out, cmds, err = buildZ88DK(proj.Z88DKTarget, srcs, exe+z88dkExtension(proj.Z88DKTarget), opts)
		} else if proj.CC65Target != "" {
			out, cmds, err = buildCC65(proj.CC65Target, srcs, exe+cc65Extension(proj.CC65Target), opts)
		} else {
			out, cmds, err = buildSNES(srcs, exe+".sfc")
		}
		for _, c := range cmds {
			fmt.Println(c)
		}
		os.Stdout.Write(out)
		return err
	}
	if opts.Win64 || proj.HasWin64 || opts.Watcom || proj.HasWatcom {
		exe += ".exe"
	}
	gba := opts.GBA || proj.HasGBA
	if gba {
		exe += ".gba"
	}
	linkOutput := exe
	if gba {
		linkOutput = gbaELFName(exe)
	}

	flags := assembleFlags(proj, opts)

	// Override directory defines with install paths if InstallPrefix is set
	if opts.InstallPrefix != "" {
		flags.Defines = installDirDefines(opts.InstallPrefix)
	}

	srcs := append([]string{proj.MainSource}, proj.DepSources...)
	compilerOutput.Reset()
	err := compileSources(srcs, linkOutput, flags)
	if err != nil {
		if retryFlags, ok := flagsForMissingHeaders(compilerOutput.String(), flags); ok {
			fmt.Println("Found pkg-config flags for the missing headers, compiling again")
			compilerOutput.Reset()
			err = compileSources(srcs, linkOutput, retryFlags)
		}
	}
	if err != nil {
		recommendPackage(proj.Includes)
		platformHints(proj.Includes)
		return err
	}
	if gba {
		out, cmds, err := gbaFinish(linkOutput, exe)
		for _, c := range cmds {
			fmt.Println(c)
		}
		os.Stdout.Write(out)
		return err
	}
	return buildExtraMains(proj, flags)
}

// compilerOutput keeps a copy of the compiler error output, so that missing headers can be detected.
var compilerOutput bytes.Buffer

// compileSources compiles and links the given source files into the output executable.
// Uses incremental compilation: each source is compiled to a .o file, then linked.
func compileSources(srcs []string, output string, flags BuildFlags) error {
	dirName := filepath.Base(mustGetwd())
	fmt.Printf("[%s] ", dirName)

	// For a single source file, compile directly (no incremental needed)
	if len(srcs) == 1 || flags.Watcom {
		args := buildCompileArgs(flags, srcs, output)
		cmd := runCompiler(flags, args)
		fmt.Println(flags.Compiler, strings.Join(compactArgs(args), " "))
		cmd.Stdout = os.Stdout
		cmd.Stderr = io.MultiWriter(os.Stderr, &compilerOutput)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("compilation failed: %w", err)
		}
		saveFlagStamp(output, flags)
		return nil
	}

	// Incremental: compile each source to .o, then link
	var objFiles []string
	needLink := false

	// Collect sources that need recompiling
	type compileJob struct {
		src string
		obj string
	}
	var jobs []compileJob

	// Different flags than the previous build means everything is recompiled
	changedFlags := flagsChanged(output, flags)

	for _, src := range srcs {
		obj := strings.TrimSuffix(src, filepath.Ext(src)) + ".o"
		objFiles = append(objFiles, obj)

		if changedFlags || needsRecompile(src, obj) {
			needLink = true
			jobs = append(jobs, compileJob{src, obj})
		}
	}

	// Check if the output binary exists
	if !fileExists(output) {
		needLink = true
	}

	if !needLink {
		fmt.Println("up to date")
		saveFlagStamp(output, flags)
		return nil
	}

	// Compile sources in parallel
	if len(jobs) > 0 {
		maxWorkers := min(runtime.NumCPU(), len(jobs))
		sem := make(chan struct{}, maxWorkers)
		var mu sync.Mutex
		var firstErr error

		var wg sync.WaitGroup
		for _, job := range jobs {
			wg.Add(1)
			go func(src, obj string) {
				defer wg.Done()

				sem <- struct{}{}
				defer func() { <-sem }()

				mu.Lock()
				if firstErr != nil {
					mu.Unlock()
					return
				}
				mu.Unlock()

				args := append(stdArgs(flags), "-MMD")
				args = append(args, flags.CFlags...)
				args = append(args, flags.Defines...)
				for _, ip := range flags.IncPaths {
					args = append(args, "-I"+ip)
				}
				args = append(args, "-c", "-o", obj, src)

				cmd := runCompiler(flags, args)
				mu.Lock()
				fmt.Println(flags.Compiler, strings.Join(compactArgs(args), " "))
				mu.Unlock()
				out, err := cmd.CombinedOutput()

				mu.Lock()
				defer mu.Unlock()
				if len(out) > 0 {
					os.Stderr.Write(out)
					compilerOutput.Write(out)
				}
				if err != nil && firstErr == nil {
					firstErr = fmt.Errorf("compiling %s: %w", src, err)
				}
			}(job.src, job.obj)
		}
		wg.Wait()

		if firstErr != nil {
			return firstErr
		}
	}

	// Link
	args := []string{"-o", output}
	args = append(args, objFiles...)
	args = append(args, flags.LDFlags...)

	cmd := runCompiler(flags, args)
	if len(jobs) > 0 {
		// The prefix printed above is already used up by the first compile line
		fmt.Printf("[%s] ", dirName)
	}
	fmt.Println(flags.Compiler, strings.Join(compactArgs(args), " "))
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, &compilerOutput)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("linking failed: %w", err)
	}
	saveFlagStamp(output, flags)

	return nil
}

// buildCompileArgs builds the full compiler arguments for a single-shot compile+link.
func buildCompileArgs(flags BuildFlags, srcs []string, output string) []string {
	if flags.Watcom {
		return watcomArgs(flags, srcs, output)
	}
	args := stdArgs(flags)
	args = append(args, flags.CFlags...)
	args = append(args, flags.Defines...)
	for _, ip := range flags.IncPaths {
		args = append(args, "-I"+ip)
	}
	args = append(args, "-o", output)
	args = append(args, srcs...)
	for _, f := range flags.LDFlags {
		if strings.HasPrefix(f, "--config=") && slices.Contains(args, f) {
			continue
		}
		args = append(args, f)
	}
	return args
}

// runCompiler executes the compiler, routing through podman/docker if ContainerImage is set.
func runCompiler(flags BuildFlags, args []string) *exec.Cmd {
	if flags.ContainerImage != "" {
		cwd, _ := os.Getwd()
		podmanDockerArgs := []string{"run", "-v", cwd + ":/home", "-w", "/home", "--rm", flags.ContainerImage, flags.Compiler}
		podmanDockerArgs = append(podmanDockerArgs, args...)
		if files.WhichCached("podman") != "" {
			return exec.Command("podman", podmanDockerArgs...)
		}
		if files.WhichCached("docker") != "" {
			return exec.Command("docker", podmanDockerArgs...)
		}
	}
	// Also fallback if podman and docker were not found
	return exec.Command(flags.Compiler, args...)
}

// needsRecompile checks if the object file needs to be rebuilt.
// Checks both source and header dependencies (via .d files from -MMD).
func needsRecompile(src, obj string) bool {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return true
	}
	objInfo, err := os.Stat(obj)
	if err != nil {
		return true // object doesn't exist
	}
	if srcInfo.ModTime().After(objInfo.ModTime()) {
		return true
	}
	// Check header dependencies from .d file
	depFile := strings.TrimSuffix(obj, ".o") + ".d"
	data, err := os.ReadFile(depFile)
	if err != nil {
		return false // no dep file, trust the source check
	}
	// Parse the .d file: format is "obj: src header1 header2 ..."
	// Lines may be continued with backslash
	content := strings.ReplaceAll(string(data), "\\\n", " ")
	for line := range strings.SplitSeq(content, "\n") {
		if _, after, ok := strings.Cut(line, ":"); ok {
			for dep := range strings.FieldsSeq(after) {
				depInfo, err := os.Stat(dep)
				if err != nil {
					return true // dependency missing; force recompile
				}
				if depInfo.ModTime().After(objInfo.ModTime()) {
					return true
				}
			}
		}
	}
	return false
}

// compactArgs shortens the args for display purposes.
func compactArgs(args []string) []string {
	if len(args) <= 20 {
		return args
	}
	result := make([]string, 0, 16)
	result = append(result, args[:10]...)
	result = append(result, "...")
	result = append(result, args[len(args)-5:]...)
	return result
}

func mustGetwd() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}

func (bf *BuildFlags) addLibraryFlags(proj Project, win64 bool) {
	// Resolve pkg-config flags for external includes
	unresolved := proj.Includes
	if hasPkgConfig() {
		seen := make(map[string]bool)
		resolvedPkgs := make(map[string]bool)
		unresolved = nil
		for _, inc := range proj.Includes {
			pkgName := pkgNameFromIncludeFor(inc, proj.GtkVersion)
			if pkgName == "" {
				name, flags := pkgConfigFlagsForHeader(inc)
				if name == "" {
					unresolved = append(unresolved, inc)
				} else if !seen[name] {
					seen[name] = true
					bf.CFlags, bf.LDFlags = mergeFlags(bf.CFlags, bf.LDFlags, flags)
				}
				continue
			}
			if seen[pkgName] {
				if !resolvedPkgs[pkgName] {
					unresolved = append(unresolved, inc)
				}
				continue
			}
			seen[pkgName] = true
			flags := pkgConfigFlags(pkgName)
			if flags != "" {
				resolvedPkgs[pkgName] = true
				bf.CFlags, bf.LDFlags = mergeFlags(bf.CFlags, bf.LDFlags, flags)
				continue
			}
			unresolved = append(unresolved, inc)
			if libExists(pkgName) {
				bf.LDFlags = appendUnique(bf.LDFlags, "-l"+pkgName)
			}
		}
	}

	// Resolve extra flags for special includes
	extraCFlags, extraLDFlags := resolveExtraFlags(proj.Includes, win64)
	bf.CFlags = appendAllUnique(bf.CFlags, extraCFlags)
	bf.LDFlags = appendAllUnique(bf.LDFlags, extraLDFlags)

	// Resolve via platform package manager for unresolved includes
	pkgCFlags, pkgLDFlags := resolveIncludesViaPackageManager(unresolved, systemIncludeDirs(), win64, bf.Compiler)
	bf.CFlags = appendAllUnique(bf.CFlags, pkgCFlags)
	bf.LDFlags = appendAllUnique(bf.LDFlags, pkgLDFlags)

	// lib/ directory
	if fileExists("lib") {
		bf.LDFlags = append(bf.LDFlags, "-Llib", "-Wl,-rpath,./lib")
		soFiles, _ := filepath.Glob("lib/*.so")
		for _, so := range soFiles {
			name := filepath.Base(so)
			name = strings.TrimPrefix(name, "lib")
			name = strings.TrimSuffix(name, ".so")
			bf.LDFlags = append(bf.LDFlags, "-l"+name)
		}
	}

	// Platform-specific library paths (e.g. -L/usr/pkg/lib on NetBSD)
	bf.LDFlags = append(bf.LDFlags, extraLDLibPaths()...)
}

func stdArgs(flags BuildFlags) []string {
	if flags.Std == "" {
		return nil
	}
	return []string{"-std=" + flags.Std}
}
