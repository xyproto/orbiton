package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/mattn/go-runewidth"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyproto/env/v2"
	"github.com/xyproto/files"
	"github.com/xyproto/mode"
	"github.com/xyproto/slay"
	"github.com/xyproto/vt"
)

// Run will attempt to run the corresponding output executable, given a source filename.
// It's an advantage if the BuildOrExport function has been successfully run first.
// The bool is true only if the command exited with an exit code != 0 and there is text on stderr,
// which implies that the error style / background color should be used when presenting the output.
func (e *Editor) Run() (string, bool, error) {
	sourceFilename, err := filepath.Abs(e.filename)
	if err != nil {
		return "", false, err
	}

	sourceDir := filepath.Dir(sourceFilename)

	pyCacheDir := filepath.Join(userCacheDir, "o", "python")
	if noWriteToCache {
		pyCacheDir = filepath.Join(sourceDir, "o", "python")
	}

	allEnv := env.Environ()

	var cmd *exec.Cmd
	emulator := false

	// Make sure not to do anything with cmd here until it has been initialized by the switch below!

	switch e.mode {
	case mode.ABC:
		stopBackgroundProcesses()
		midiFilename := filepath.Join(tempDir, "o.mid")
		if soundFont := findSoundFont(); soundFont != "" && files.WhichCached("fluidsynth") != "" {
			cmd = exec.Command("fluidsynth", "-n", "-i", "-q", soundFont, midiFilename)
			break
		}
		var audioOutputFlag string
		if isLinux {
			audioOutputFlag = "-Oj" // jack
		} else if isDarwin {
			audioOutputFlag = "-Od" // macOS
		}
		cmd = exec.Command("timidity", "--quiet", audioOutputFlag, midiFilename)
	case mode.Octo:
		rom := strings.TrimSuffix(sourceFilename, filepath.Ext(sourceFilename)) + ".ch8"
		if cmd = slay.Chip8EmulatorCommand(rom); cmd == nil {
			return "", false, errors.New("please install Octo (octo-run) to run " + filepath.Base(rom))
		}
		cmd = guiCommand(cmd.Path, cmd.Args[1:]...)
	case mode.VersionChecker:
		cmd = exec.Command("pkgctl version check", sourceFilename)
	case mode.Shell:
		cmd = exec.Command("bash", sourceFilename)
	case mode.Fish:
		cmd = exec.Command("fish", sourceFilename)
	case mode.Oil:
		cmd = exec.Command("ysh", sourceFilename)
	case mode.Chuck:
		stopBackgroundProcesses()
		cmd = exec.Command("chuck", sourceFilename)
	case mode.Clojure:
		cmd = exec.Command("clojure", "-M", sourceFilename) // single file
	case mode.Fennel:
		if files.Exists(filepath.Join(sourceDir, "main.lua")) && files.WhichCached("love") != "" {
			cmd = exec.Command("love", ".")
		} else {
			cmd = exec.Command("fennel", sourceFilename)
		}
		cmd.Dir = sourceDir
	case mode.CMake:
		cmd = exec.Command("cmake", "-B", "build", "-D", "CMAKE_BUILD_TYPE=Debug", "-S", sourceDir)
	case mode.Kotlin:
		jarName := e.exeName(sourceFilename, false) + ".jar"
		cmd = exec.Command("java", "-jar", jarName)
	case mode.Go:
		if strings.HasSuffix(sourceFilename, "_test.go") {
			if testName := e.FindCurrentFunctionName(); strings.HasPrefix(testName, "Test") {
				cmd = exec.Command("go", "test", "-run", "^"+testName+"$", ".")
			} else {
				cmd = exec.Command("go", "test", ".")
			}
		} else if files.Exists("go.mod") {
			cmd = exec.Command("go", "run", ".")
		} else {
			cmd = exec.Command("go", "run", sourceFilename)
		}
	case mode.Hare:
		cmd = exec.Command("hare", "run", sourceFilename)
	case mode.Haskell:
		cmd = exec.Command("runhaskell", sourceFilename)
	case mode.OCaml:
		cmd = exec.Command("ocaml", sourceFilename)
	case mode.Ruby:
		cmd = exec.Command("ruby", sourceFilename)
	case mode.Scheme:
		cmd = exec.Command("guile", sourceFilename)
	case mode.StandardML:
		cmd = exec.Command("poly", "--script", sourceFilename)
	case mode.Gleam:
		cmd = exec.Command("gleam", "run")
		parentDir := filepath.Clean(filepath.Join(sourceDir, ".."))
		grandParentDir := filepath.Clean(filepath.Join(sourceDir, "..", ".."))
		if files.IsFile(filepath.Join(sourceDir, "gleam.toml")) {
			cmd.Dir = sourceDir
		} else if files.IsFile(filepath.Join(parentDir, "gleam.toml")) {
			cmd.Dir = parentDir
		} else if files.IsFile(filepath.Join(grandParentDir, "gleam.toml")) {
			cmd.Dir = grandParentDir
		} else {
			// standalone file: use the temporary Gleam project
			gleamTmpDir := filepath.Join(userCacheDir, "o", "gleam")
			if err := os.MkdirAll(filepath.Join(gleamTmpDir, "src"), 0o755); err != nil {
				return "", false, err
			}
			gleamToml := "name = \"main\"\nversion = \"0.1.0\"\n\n[dependencies]\ngleam_stdlib = \">= 0.44.0 and < 2.0.0\"\n"
			if err := os.WriteFile(filepath.Join(gleamTmpDir, "gleam.toml"), []byte(gleamToml), 0o644); err != nil {
				return "", false, err
			}
			if data, err := os.ReadFile(sourceFilename); err != nil {
				return "", false, err
			} else if err := os.WriteFile(filepath.Join(gleamTmpDir, "src", "main.gleam"), data, 0o644); err != nil {
				return "", false, err
			}
			cmd.Dir = gleamTmpDir
		}
	case mode.Lilypond:
		ext := filepath.Ext(sourceFilename)
		firstName := strings.TrimSuffix(filepath.Base(sourceFilename), ext)
		pdfFilename := firstName + ".pdf"
		switch {
		case isDarwin:
			cmd = exec.Command("open", pdfFilename)
		case isWindows:
			cmd = exec.Command("cmd", "/C", "start", "", pdfFilename)
		default:
			cmd = guiCommand("xdg-open", pdfFilename)
		}
	case mode.Markdown:
		cmd = exec.Command("algernon", "-m", sourceFilename)
	case mode.Lua:
		if e.LuaLove() {
			const macLovePath = "/Applications/love.app/Contents/MacOS/love"
			if files.WhichCached("love") != "" {
				cmd = exec.Command("love", ".")
			} else if isDarwin && files.Exists(macLovePath) {
				cmd = exec.Command(macLovePath, sourceFilename)
			} else {
				return "", false, errors.New("please install LÖVE")
			}
		} else if e.LuaLovr() {
			const macLovrPath = "/Applications/lovr.app/Contents/MacOS/lovr"
			if files.WhichCached("lovr") != "" {
				cmd = exec.Command("lovr", sourceFilename)
			} else if isDarwin && files.Exists(macLovrPath) {
				cmd = exec.Command(macLovrPath, sourceFilename)
			} else {
				return "", false, errors.New("please install LÖVR")
			}
		} else {
			cmd = exec.Command("lua", sourceFilename)
		}
	case mode.Brim:
		cmd = exec.Command(filepath.Join(sourceDir, e.exeName(e.filename, true)))
	case mode.C, mode.Cpp:
		emulator = true
		if rom := builtROM(sourceDir, ".gba"); rom != "" {
			if cmd = slay.GBAEmulatorCommand(rom); cmd == nil {
				return "", false, errors.New("please install mGBA to run " + filepath.Base(rom))
			}
		} else if rom := builtROM(sourceDir, ".sfc"); rom != "" {
			if cmd = slay.SNESEmulatorCommand(rom); cmd == nil {
				return "", false, errors.New("please install ZSNES or Snes9x to run " + filepath.Base(rom))
			}
		} else if tap := builtROM(sourceDir, ".tap"); tap != "" {
			if cmd = slay.ZXEmulatorCommand(tap); cmd == nil {
				return "", false, errors.New("please install Fuse to run " + filepath.Base(tap))
			}
		} else if prg := builtROM(sourceDir, ".prg"); prg != "" {
			if cmd = slay.CBMEmulatorCommand(prg); cmd == nil {
				return "", false, errors.New("please install VICE (x64sc, x128 or xvic) to run " + filepath.Base(prg))
			}
		} else if rom := builtROM(sourceDir, ".nes"); rom != "" {
			if cmd = slay.NESEmulatorCommand(rom); cmd == nil {
				return "", false, errors.New("please install an NES emulator, like FCEUX or Nestopia, to run " + filepath.Base(rom))
			}
		} else if exe := dosExecutable(sourceDir, sourceFilename); exe != "" {
			if cmd = dosboxCommand(exe); cmd == nil {
				return "", false, errors.New("please install DOSBox-X, DOSBox Staging or DOSBox to run " + filepath.Base(exe))
			}
		} else {
			emulator = false
			exe := slay.MakefileRunProgram(sourceDir)
			if exe == "" || !files.IsFile(filepath.Join(sourceDir, exe)) {
				exe = e.exeName(e.filename, true)
				if !files.IsFile(filepath.Join(sourceDir, exe)) {
					if winExe := windowsExecutable(sourceDir, sourceFilename); winExe != "" {
						exe = winExe
					}
				}
			}
			cmd = exec.Command(filepath.Join(sourceDir, exe))
		}
	case mode.Make:
		cmd = exec.Command("make")
	case mode.Java:
		cmd = exec.Command("java", "-jar", "main.jar")
	case mode.Just:
		cmd = exec.Command("just")
	case mode.Odin:
		if efn := e.exeName(e.filename, true); files.IsExecutable(filepath.Join(sourceDir, efn)) {
			cmd = exec.Command(filepath.Join(sourceDir, efn))
		}
	case mode.Perl:
		cmd = exec.Command("perl", sourceFilename)
	case mode.Python:
		// Special support for Poetry and Flask
		if (files.Exists("pyproject.toml") || files.Exists("poetry.lock")) && files.WhichCached("poetry") != "" {
			if strings.Contains(e.String(), "import Flask") {
				cmd = exec.Command("poetry", "run", "python", "-m", "flask", "--app", sourceFilename, "run")
				if isDarwin {
					cmd.Args[2] = "python3"
				}
				e.flaskApplication.Store(true)
			} else {
				cmd = exec.Command("poetry", "run", "python", sourceFilename)
				if isDarwin {
					cmd.Args[2] = "python3"
				}
			}
		} else {
			cmd = exec.Command("python", sourceFilename)
			if isDarwin {
				cmd.Args[0] = "python3"
			}
		}
		allEnv = append(allEnv, "PYTHONUTF8=1")
		if !files.Exists(pyCacheDir) {
			if err := os.MkdirAll(pyCacheDir, 0o700); err != nil {
				return "", false, err
			}
		}
		allEnv = append(allEnv, "PYTHONPYCACHEPREFIX="+pyCacheDir)
	case mode.SuperCollider:
		stopBackgroundProcesses()
		// Check if the file needs s.waitForBoot wrapper
		content := e.String()
		if !strings.Contains(content, "s.waitForBoot") && !strings.Contains(content, "s.boot") {
			// Create a temporary file with the wrapper
			tempFile := filepath.Join(tempDir, "_o_tmp.sc")
			wrappedContent := fmt.Sprintf("s.waitForBoot({\n%s\n});", strings.TrimSpace(content))
			if err := os.WriteFile(tempFile, []byte(wrappedContent), 0644); err != nil {
				return "", false, err
			}
			cmd = exec.Command("sclang", tempFile)
		} else {
			cmd = exec.Command("sclang", sourceFilename)
		}
	case mode.Assembly:
		if com := filepath.Join(sourceDir, e.exeName(e.filename, false)+".com"); isDOSAssembly(e.String()) && files.IsFile(com) {
			if cmd = dosboxCommand(com); cmd == nil {
				return "", false, errors.New("please install DOSBox-X, DOSBox Staging or DOSBox to run " + filepath.Base(com))
			}
		} else if rom := assemblyROM(sourceDir); e.slayAssembly(sourceDir) && rom != "" {
			if cmd = romCommand(rom); cmd == nil {
				return "", false, errors.New("could not find an emulator for " + filepath.Base(rom))
			}
		} else {
			cmd = exec.Command(filepath.Join(sourceDir, e.exeName(e.filename, true)))
		}
	default:
		cmd = exec.Command(filepath.Join(sourceDir, e.exeName(e.filename, true)))
	}

	if cmd == nil {
		return "", false, errors.New("could not find the built executable")
	}

	if cmd.Dir == "" {
		cmd.Dir = sourceDir
	}

	// If inputFileWhenRunning has been specified (or is input.txt),
	// check if that file can be used as stdin for the command to be run
	if inputFileWhenRunning != "" && files.Exists(inputFileWhenRunning) {
		inputFile, err := os.Open(inputFileWhenRunning)
		if err != nil {
			// Do not retry until the editor has been started again
			inputFileWhenRunning = ""
		} else {
			defer inputFile.Close()
			// Use the file as the input for stdin
			cmd.Stdin = inputFile
		}
	}

	// Disable colored text in applications that are run with Orbiton.
	// TODO: Document this.
	allEnv = append(allEnv, "NO_COLOR=1")

	// Set the command environment to the parent environment + changes
	cmd.Env = append(cmd.Env, allEnv...)

	// For Python, save the run command
	if e.mode == mode.Python {
		saveCommand(cmd)
	}

	kmscon := env.Bool("TINYHAT_KMSCON")
	if kmscon {
		fmt.Print("\033]setBackground\a")
		time.Sleep(200 * time.Millisecond)
	}
	output, err := CombinedOutputSetPID(cmd)
	if kmscon {
		fmt.Print("\033]setForeground\a")
	}
	if emulator && err == nil {
		output = ""
	}

	// filter gleam build/run progress lines from the output
	if e.mode == mode.Gleam {
		var filtered []string
		for line := range strings.SplitSeq(output, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, "Compiling ") || strings.HasPrefix(trimmed, "Compiled ") ||
				strings.HasPrefix(trimmed, "Running ") || strings.HasPrefix(trimmed, "Resolving ") ||
				strings.HasPrefix(trimmed, "Downloading ") || strings.HasPrefix(trimmed, "Downloaded ") ||
				strings.HasPrefix(trimmed, "Added ") {
				continue
			}
			filtered = append(filtered, line)
		}
		output = strings.Join(filtered, "\n")
	}

	if e.mode != mode.ABC {
		errorButTextOnStdoutOrStderr := err != nil && len(output) > 0 // error and output, or just success
		return trimRightSpace(stripTerminalCodes(output)), errorButTextOnStdoutOrStderr, nil
	}
	// error and no text on stdout/stderr
	return "", false, err
}

// fitOutputLines expands tabs and trims the given lines so that they fit within width columns and height rows,
// keeping the last lines and marking the cut with "[...]"
func fitOutputLines(lines []string, width, height int) []string {
	if width < 1 || height < 1 {
		return nil
	}
	fitted := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.ReplaceAll(line, "\t", "    ")
		if runewidth.StringWidth(line) > width {
			line = runewidth.Truncate(line, width, "…")
		}
		fitted = append(fitted, line)
	}
	if len(fitted) > height {
		keep := height - 1
		if keep < 1 {
			return fitted[len(fitted)-height:]
		}
		fitted = append([]string{"[...]"}, fitted[len(fitted)-keep:]...)
	}
	return fitted
}

// DrawOutput will draw a pane with the 5 last lines of the given output
func (e *Editor) DrawOutput(c *vt.Canvas, maxLines int, title, collectedOutput string, backgroundColor vt.AttributeColor, repositionCursorAfterDrawing, rightHandSide bool) {
	e.waitWithRedrawing.Store(true)

	w := c.Width()

	// Get the last maxLine lines, and create a string slice
	lines := strings.Split(collectedOutput, "\n")
	if l := len(lines); l > maxLines {
		lines = lines[l-maxLines:]
		// Add "[...]" as the first line
		lines = append([]string{"[...]", ""}, lines...)
	}

	boxMinWidth := w - 9

	maxLineLength := maxLength(lines)

	if maxLineLength < int(boxMinWidth) {
		boxMinWidth = uint(maxLineLength + 7)
	}

	// First create a box the size of the entire canvas
	canvasBox := NewCanvasBox(c)

	lowerBox := NewBox()

	if rightHandSide {
		lowerBox.LowerRightPlacement(canvasBox, int(boxMinWidth))
	} else {
		lowerBox.LowerLeftPlacement(canvasBox, int(boxMinWidth))
	}

	if title == "" {
		lowerBox.H = 5
	}

	if e.flaskApplication.Load() {
		lowerBox.X -= 7
		lowerBox.W += 7
	}

	lowerBox.Y -= 7
	lowerBox.H += 7
	lowerBox.W -= 2

	// Then create a list box
	listBox := NewBox()
	listBox.FillWithMargins(lowerBox, 1, 2)
	lines = fitOutputLines(lines, listBox.W, listBox.H)

	// Get the current theme for the stdout box
	bt := e.NewBoxTheme()
	bt.Background = &backgroundColor
	bt.UpperEdge = bt.LowerEdge

	e.DrawBox(bt, c, lowerBox)

	if title != "" {
		e.DrawTitle(bt, c, lowerBox, title, true)
	}

	e.DrawList(bt, c, listBox, lines, -1)

	// Blit
	c.HideCursorAndDraw()

	// Reposition the cursor
	if repositionCursorAfterDrawing {
		e.EnableAndPlaceCursor(c)
	}
}

func onTinyHatConsole() bool {
	return env.Bool("TINYHAT_KMSCON") && !env.Has("WAYLAND_DISPLAY") && files.WhichCached("dwl") != ""
}

func guiCommand(name string, args ...string) *exec.Cmd {
	if !onTinyHatConsole() {
		return exec.Command(name, args...)
	}
	quoted := make([]string, 0, len(args)+1)
	for _, a := range append([]string{name}, args...) {
		quoted = append(quoted, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
	}
	return exec.Command("dwl", "-1", "-s", "exec "+strings.Join(quoted, " "))
}

func runOnConsole(cmd *exec.Cmd) error {
	fmt.Print("\033]setBackground\a")
	time.Sleep(200 * time.Millisecond)
	err := cmd.Run()
	fmt.Print("\033]setForeground\a")
	return err
}

// CombinedOutputSetPID runs the command and returns its combined standard output and standard error.
// It also assignes the PID to the global runPID variable, right after the command has started.
func CombinedOutputSetPID(c *exec.Cmd) (string, error) {
	if c.Stdout != nil || c.Stderr != nil {
		return "", errors.New("exec: stdout or stderr has already been set")
	}
	// Prepare a single buffer for both stdout and stderr
	var b bytes.Buffer
	c.Stdout = &b
	c.Stderr = &b
	// Start the process in the background
	err := c.Start()
	if err != nil {
		return b.String(), err
	}
	// Get the PID of the running process
	if c.Process != nil {
		runPID.Store(int64(c.Process.Pid))
	} else {
		runPID.Store(-1)
	}
	// Wait for the process to complete
	err = c.Wait()
	// Ignore the error if the process was killed
	if err != nil && err.Error() == "signal: killed" { // ignore it if this process was killed
		err = nil
	}
	// Return the output bytes and the error, if any
	return b.String(), err
}

// slayAssembly returns true if the current file is assembly that slay can build: 6502 or 65816 assembly for ca65
// (for the C64, C128, VIC-20, NES or SNES), or assembly for another platform than DOS in a directory with a
// Makefile that has a run: rule
func (e *Editor) slayAssembly(sourceDir string) bool {
	if e.mode != mode.Assembly || isDOSAssembly(e.String()) {
		return false
	}
	if slay.AssemblyTarget(e.String()) != "" {
		return true
	}
	_, ok := slay.MakefileRunTargets(sourceDir)
	return ok
}

// assemblyROM returns the path to the program that was built from an assembly project by slay,
// or the file that the run: rule of the Makefile starts, or an empty string if there is none
func assemblyROM(sourceDir string) string {
	for _, ext := range []string{".prg", ".nes", ".sfc", ".gba"} {
		if rom := builtROM(sourceDir, ext); rom != "" {
			return rom
		}
	}
	return makefileRunFile(sourceDir)
}

// makefileRunFile returns the path to the file that the run: rule of the Makefile in the given directory starts,
// or an empty string if there is none
func makefileRunFile(sourceDir string) string {
	if name := slay.MakefileRunProgram(sourceDir); name != "" {
		if path := filepath.Join(sourceDir, name); files.IsFile(path) {
			return path
		}
	}
	return ""
}

func findSoundFont() string {
	for _, prefix := range []string{"/usr/share", "/usr/local/share", "/opt/homebrew/share"} {
		for _, pattern := range []string{"soundfonts/default.sf2", "soundfonts/FluidR3_GM*.sf2", "soundfonts/GeneralUser*.sf[23]", "sounds/sf2/default-GM.sf2", "sounds/sf2/FluidR3_GM.sf2", "scummvm/Roland_SC-55.sf2"} {
			matches, _ := filepath.Glob(filepath.Join(prefix, pattern))
			for _, soundFont := range matches {
				if files.IsFile(soundFont) {
					return soundFont
				}
			}
		}
	}
	return ""
}

// romCommand returns a command for running the given ROM or program file in an emulator, chosen by slay.
// Files that are not ROMs or programs for an emulator are run directly.
// Returns nil if no suitable emulator is installed.
func romCommand(rom string) *exec.Cmd {
	switch strings.ToLower(filepath.Ext(rom)) {
	case ".prg", ".nes", ".sfc", ".smc", ".gba", ".tap", ".tzx", ".z80", ".sna", ".szx":
		return slay.EmulatorCommand(rom)
	}
	return exec.Command(rom)
}

// builtROM returns the path to the ROM with the given extension that slay builds in the given
// directory, or an empty string if there is none.
func builtROM(sourceDir, ext string) string {
	name := filepath.Base(sourceDir)
	if name == "src" {
		name = "main"
	}
	if rom := filepath.Join(sourceDir, name+ext); files.IsFile(rom) {
		return rom
	}
	return ""
}

// dosExecutable returns the path to a DOS program that was built in the given directory,
// or an empty string if there is none. Windows executables are not DOS programs.
func dosExecutable(sourceDir, sourceFilename string) string {
	firstName := strings.TrimSuffix(filepath.Base(sourceFilename), filepath.Ext(sourceFilename))
	candidates := []string{firstName, filepath.Base(sourceDir), "main"}
	if matches, err := filepath.Glob(filepath.Join(sourceDir, "*.[eE][xX][eE]")); err == nil {
		for _, match := range matches {
			candidates = append(candidates, strings.TrimSuffix(filepath.Base(match), filepath.Ext(match)))
		}
	}
	for _, name := range candidates {
		for _, ext := range []string{".exe", ".EXE"} {
			if exe := filepath.Join(sourceDir, name+ext); isDOSExecutable(exe) {
				return exe
			}
		}
	}
	return ""
}

func windowsExecutable(sourceDir, sourceFilename string) string {
	firstName := strings.TrimSuffix(filepath.Base(sourceFilename), filepath.Ext(sourceFilename))
	for _, name := range []string{filepath.Base(sourceDir), firstName, "main"} {
		if exe := name + ".exe"; files.IsFile(filepath.Join(sourceDir, exe)) {
			return exe
		}
	}
	return ""
}

// isDOSExecutable checks if the given file is an MZ executable without a Windows NE or PE header
func isDOSExecutable(filename string) bool {
	f, err := os.Open(filename)
	if err != nil {
		return false
	}
	defer f.Close()
	header := make([]byte, 64)
	if _, err := f.ReadAt(header, 0); err != nil || string(header[:2]) != "MZ" {
		return false
	}
	peOffset := int64(binary.LittleEndian.Uint32(header[0x3c:]))
	signature := make([]byte, 4)
	if _, err := f.ReadAt(signature, peOffset); err != nil {
		return true
	}
	return string(signature) != "PE\x00\x00" && string(signature[:2]) != "NE"
}

// dosboxCommand returns a command that runs the given DOS program in DOSBox-X, DOSBox Staging
// or DOSBox, whichever is found first, or nil if none of them are installed.
func dosboxCommand(exe string) *exec.Cmd {
	for _, name := range []string{"dosbox-x", "dosbox-staging", "dosbox"} {
		p := files.WhichCached(name)
		if p == "" {
			continue
		}
		var args []string
		if name == "dosbox-x" {
			args = append(args, "-fastlaunch")
		}
		args = append(args, "-fullscreen", exe, "-exit")
		cmd := exec.Command(p, args...)
		cmd.Dir = filepath.Dir(exe)
		cmd.Env = []string{"TINYHAT_HOTKEYS=0"}
		return cmd
	}
	return nil
}

// isDOSAssembly checks if the given assembly source code is for a DOS .com program, which starts with org 100h
func isDOSAssembly(sourceCode string) bool {
	for line := range strings.SplitSeq(sourceCode, "\n") {
		if i := strings.IndexByte(line, ';'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(strings.ToLower(strings.Trim(strings.TrimSpace(line), "[]")))
		if len(fields) == 2 && fields[0] == "org" && (fields[1] == "100h" || fields[1] == "0x100" || fields[1] == "256") {
			return true
		}
	}
	return false
}
