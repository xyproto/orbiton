// main is the main package for the o editor
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/pflag"
	"github.com/xyproto/clip"
	"github.com/xyproto/digraph"
	"github.com/xyproto/env/v2"
	"github.com/xyproto/files"
	"github.com/xyproto/imagepreview"
	"github.com/xyproto/megafile"
	"github.com/xyproto/slay"
	"github.com/xyproto/themes"
	"github.com/xyproto/vt"
)

const (
	versionString = "Orbiton 2.75.0"

	// Timing for slow terminals (vt100, vt220, linux/BSD consoles)
	slowReadTimeout = 50 * time.Millisecond
	slowEscTimeout  = 250 * time.Millisecond

	// Timing for fast terminals (xterm, alacritty, konsole, etc.)
	fastReadTimeout = 2 * time.Millisecond
	fastEscTimeout  = 50 * time.Millisecond
)

var (
	editorLaunchTime = time.Now()

	// The executable name is in arg 0
	editorExecutable = filepath.Base(os.Args[0]) // using os.Args to get the executable name

	// quitMut disallows Exit(1) while a file is being saved
	quitMut sync.Mutex

	// avoid writing to ~/.cache ?
	noWriteToCache bool

	cacheDirForDoc = files.ShortPath(filepath.Join(userCacheDir, "o"))

	// Only for the filename completion, when starting the editor
	probablyDoesNotWantToEditExtensions = []string{".7z", ".a", ".bak", ".core", ".exe", ".gz", ".img", ".lock", ".o", ".out", ".pkg", ".pyc", ".pyo", ".swp", ".tar", ".tmp", ".xz", ".zip"}

	// For when building and running programs with ctrl-space
	inputFileWhenRunning string

	// Check if the parent process is "man"
	parentIsMan *bool

	// Build release executables when ctrl-space is pressed, or projects when no filenames are given
	releaseBuildFlag bool

	// Best available book mode: graphical if supported, text otherwise
	bookModeFlag bool

	// Text book mode: soft wrap, no graphics, word count
	bookModeTextFlag bool

	// Graphical book mode: Kitty/iTerm2/Sixel rendering
	bookModeGraphicalFlag bool

	// An empty *Ollama struct
	ollama = NewOllama()

	// Check if TERM is set to vt100
	envVT100 = env.Str("TERM") == "vt100"

	// Check if TERM is set to vt100 or vt220 for ASCII fallback
	useASCII = envVT100 || env.Str("TERM") == "vt220"

	// Check if NO_COLOR or vt100 is set
	envNoColor = env.Bool("NO_COLOR") || envVT100

	// Arguments given on the command line
	globalArgs []string
)

// getExecutablePath returns the best path to use for re-executing the editor
func getExecutablePath() string {
	if exePath, err := os.Executable(); err == nil {
		return exePath
	}
	return os.Args[0]
}

// getEditorCommand returns the command string to use for megafile
func getEditorCommand() string {
	return getExecutablePath() + " -y"
}

func main() {
	slay.ProgName = "o -b"
	slay.ProgURL = "https://github.com/xyproto/orbiton"

	os.Setenv("ORBITON", "1") // set ORBITON to 1, for Megafile

	// When launched as PID 1 (e.g. booted with init=/usr/bin/o), reap orphaned
	// child processes so they don't pile up as zombies. The editor also never
	// exits in this mode (see the main loop below) so the kernel doesn't panic.
	if runningAsInit() {
		go reapZombies()
	}

	var (
		buildFlag              bool
		catFlag                bool
		clearLocksFlag         bool
		copyFlag               bool
		createDirectoriesFlag  bool
		debugModeFlag          bool
		forceFlag              bool
		fmtFlag                bool
		helpFlag               bool
		lastCommandFlag        bool
		listDigraphsFlag       bool
		monitorAndReadOnlyFlag bool
		nanoMode               bool
		noApproxMatchFlag      bool
		noCacheFlag            bool
		ollamaEnabled          bool
		pasteFlag              bool
		quickHelpFlag          bool
		noQuickHelpFlag        bool
		versionFlag            bool
		searchAndOpenFlag      bool
		escToExitFlag          bool
		cycleFilenamesFlag     bool // for internal use
		upsieFlag              bool
	)

	// Available short options: j A C D E F H I J K L M N O P Q R S U V W X Y Z

	pflag.BoolVarP(&buildFlag, "build", "b", false, "Try to build the file instead of editing it")
	pflag.BoolVarP(&catFlag, "list", "t", false, "List the file with colors instead of editing it")
	pflag.BoolVarP(&clearLocksFlag, "clear-locks", "e", false, "clear all file locks")
	pflag.BoolVarP(&copyFlag, "copy", "c", false, "copy a file into the clipboard and quit")
	pflag.BoolVarP(&createDirectoriesFlag, "create-dir", "k", false, "create directories when opening a new file")
	pflag.BoolVarP(&debugModeFlag, "debug", "d", false, "start in debug mode")
	pflag.BoolVarP(&forceFlag, "force", "f", false, "open even if already open")
	pflag.BoolVarP(&fmtFlag, "fmt", "F", false, "Format the file in place and quit (headless: no TTY, no UI)")
	pflag.BoolVarP(&helpFlag, "help", "h", false, "quick overview of hotkeys and flags")
	pflag.BoolVarP(&lastCommandFlag, "last-command", "l", false, "output the last build or format command")
	pflag.BoolVarP(&listDigraphsFlag, "digraphs", "s", false, "List digraphs")
	pflag.BoolVarP(&monitorAndReadOnlyFlag, "monitor", "m", false, "open read-only and monitor for changes")
	pflag.BoolVarP(&nanoMode, "nano", "a", false, "Nano/Pico mode")
	pflag.BoolVarP(&noApproxMatchFlag, "noapprox", "x", false, "Disable approximate filename matching")
	pflag.BoolVarP(&noCacheFlag, "no-cache", "n", false, "don't write anything to cache directory")
	pflag.BoolVarP(&ollamaEnabled, "ollama", "o", env.Bool("ORBITON_OLLAMA"), "enable Ollama-specific features")
	pflag.BoolVarP(&pasteFlag, "paste", "p", false, "paste the clipboard into the file and quit")
	pflag.BoolVarP(&releaseBuildFlag, "release", "r", false, "build release executables when ctrl-space is pressed, or projects when no filenames are given")
	pflag.BoolVarP(&bookModeFlag, "book", "B", false, "open in best available book mode (graphical if the terminal supports it, text otherwise)")
	pflag.BoolVarP(&bookModeTextFlag, "book-mode-text", "T", false, "open in text book mode: soft wrap, plain text, word count")
	pflag.BoolVarP(&bookModeGraphicalFlag, "book-mode-graphical", "G", false, "open in graphical book mode (requires Kitty, iTerm2 or Sixel support)")
	pflag.BoolVarP(&quickHelpFlag, "quick-help", "q", false, "always display the quick help when starting")
	pflag.BoolVarP(&noQuickHelpFlag, "no-quick-help", "z", false, "never display the quick help when starting")
	pflag.BoolVarP(&versionFlag, "version", "v", false, "version information")
	pflag.StringVarP(&inputFileWhenRunning, "input-file", "i", "input.txt", "input file when building and running programs")
	pflag.BoolVarP(&searchAndOpenFlag, "glob", "g", false, "open the first filename that matches the given glob (recursively)")
	pflag.BoolVarP(&escToExitFlag, "esc", "y", false, "press Esc to exit the program")
	pflag.BoolVarP(&cycleFilenamesFlag, "cycle", "w", false, "cycle files with ctrl-n and ctrl-p (for internal use)")
	pflag.BoolVarP(&upsieFlag, "upsie", "u", false, "show uname+uptime info and exit")

	pflag.CommandLine.MarkHidden("cycle")

	pflag.Parse()

	// -T and -G both imply -B
	if bookModeTextFlag || bookModeGraphicalFlag {
		bookModeFlag = true
	}

	if versionFlag {
		fmt.Println(versionString)
		return
	}

	if upsieFlag {
		const fullKernelVersion = false
		if taggedUptimeString, err := megafile.UpsieString(fullKernelVersion); err != nil {
			vt.Println("up")
		} else {
			vt.Println(taggedUptimeString)
		}
		return
	}

	if (ollamaEnabled || helpFlag) && ollama.FindModel() {
		// Used by the --help output, ollamaText is "Use Ollama" before this
		ollamaHelpText += fmt.Sprintf(" and %q", strings.TrimSuffix(ollama.ModelName, ":latest"))
		if env.No("OLLAMA_MODEL") {
			ollamaHelpText += " or $OLLAMA_MODEL"
		}
	}

	if helpFlag && !buildFlag {
		Usage()
		return
	}

	if listDigraphsFlag {
		digraph.PrintTable()
		return
	}

	// Output the last used build, export or format command
	if lastCommandFlag {
		lastCommand, err := readLastCommand()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(lastCommand)
		return
	}

	if ollamaEnabled {
		if err := ollama.LoadModel(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	noWriteToCache = noCacheFlag || monitorAndReadOnlyFlag

	var (
		// Get the first rune of the executable name
		firstLetterOfExecutable = []rune(strings.ToLower(editorExecutable))[0]
		args                    = pflag.Args() // using pflag.Args() to get the non-flag arguments
		argsGiven               = len(args) > 0
	)

	globalArgs = args

	// Handle the copy flag / mode - before reading from stdin
	if copyFlag || firstLetterOfExecutable == 'c' {
		// If no filename argument or stdin indicators, copy from stdin
		if !argsGiven || (len(args) == 1 && (args[0] == "-" || args[0] == "/dev/stdin")) {
			// Copy from stdin to clipboard
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				fmt.Fprintf(os.Stderr, "error reading from stdin: %v\n", err)
				os.Exit(1)
			}

			const primaryClipboard = false
			if err := clip.WriteAll(string(data), primaryClipboard); err != nil {
				fmt.Fprintf(os.Stderr, "error writing to clipboard: %v\n", err)
				os.Exit(1)
			}

			n := len(data)
			plural := "s"
			if n == 1 {
				plural = ""
			}
			fmt.Printf("Copied %d byte%s from stdin to the clipboard.\n", n, plural)
			return
		}

		// If filename is provided with copy flag, copy from file
		if argsGiven {
			filename := args[0]
			const primaryClipboard = false
			n, tailString, err := SetClipboardFromFile(filename, primaryClipboard)
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				os.Exit(1)
			} else if n == 0 {
				fmt.Fprintf(os.Stderr, "Copied 0 bytes from %s\n", filename)
				os.Exit(1)
			}
			plural := "s"
			if n == 1 {
				plural = ""
			}
			if tailString != "" {
				if envNoColor {
					fmt.Printf("Copied %d byte%s from %s to the clipboard. Tail bytes: %s\n", n, plural, filename, strings.TrimSpace(strings.ReplaceAll(tailString, "\n", "\\n")))
				} else {
					fmt.Printf("Copied %s%d%s byte%s from %s to the clipboard. Tail bytes: %s%s%s\n", vt.Yellow, n, vt.Stop(), plural, filename, vt.LightCyan, strings.TrimSpace(strings.ReplaceAll(tailString, "\n", "\\n")), vt.Stop())
				}
			} else {
				fmt.Printf("Copied %d byte%s from %s to the clipboard.\n", n, plural, filename)
			}
			if catFlag {
				// List the file in a colorful way and quit
				quitCat(&FilenameOrData{filename, []byte{}, 0, false})
			}
			return
		}
	}

	// Handle paste flag
	if pasteFlag || firstLetterOfExecutable == 'p' {
		if !argsGiven {
			fmt.Fprintf(os.Stderr, "paste flag requires a filename\n")
			os.Exit(1)
		}
		filename := args[0]
		const primaryClipboard = false
		n, headString, tailString, err := WriteClipboardToFile(filename, forceFlag, primaryClipboard)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		} else if n == 0 {
			fmt.Fprintf(os.Stderr, "Wrote 0 bytes to %s\n", filename)
			os.Exit(1)
		}
		// chmod +x if this looks like a shell script or is in ie. /usr/bin
		if filepath.Ext(filename) == ".sh" || files.BinDirectory(filename) || strings.HasPrefix(headString, "#!") {
			os.Chmod(filename, 0o755)
		}
		if tailString != "" {
			if envNoColor {
				fmt.Printf("Wrote %d bytes to %s from the clipboard. Tail bytes: %s\n", n, filename, strings.TrimSpace(strings.ReplaceAll(tailString, "\n", "\\n")))
			} else {
				fmt.Printf("Wrote %s%d%s bytes to %s from the clipboard. Tail bytes: %s%s%s\n", vt.Red, n, vt.Stop(), filename, vt.LightBlue, strings.TrimSpace(strings.ReplaceAll(tailString, "\n", "\\n")), vt.Stop())
			}
		} else {
			fmt.Printf("Wrote %d bytes to %s from the clipboard.\n", n, filename)
		}
		if catFlag {
			// List the file in a colorful way and quit
			quitCat(&FilenameOrData{filename, []byte{}, 0, false})
		}
		return
	}

	// If the -e flag is given, clear all file locks and exit.
	if clearLocksFlag {
		lockErr := os.Remove(defaultLockFile)

		// Also remove the portal file
		portalErr := ClearPortal()

		switch {
		case lockErr == nil && portalErr != nil:
			fmt.Println("All locks clear.")
		case lockErr == nil && portalErr == nil:
			fmt.Println("All locks clear, and the portal has been closed.")
		case lockErr != nil && portalErr == nil:
			fmt.Fprintf(os.Stderr, "Closed the portal, but could not clear locks: %v\n", lockErr)
			os.Exit(1)
		default: // both errors are non-nil
			fmt.Fprintf(os.Stderr, "Could not clear locks: %v\n", lockErr)
			os.Exit(1)
		}
		return
	}

	traceStart() // if building with -tags trace

	var (
		fnord         FilenameOrData
		lineNumber    LineNumber
		colNumber     ColNumber
		stdinFilename = !argsGiven || (len(args) == 1 && (args[0] == "-" || args[0] == "/dev/stdin"))
		osudoMode     = editorExecutable == "osudo" || editorExecutable == "visudo"
		gameMode      = firstLetterOfExecutable == 'f' || firstLetterOfExecutable == 'g'
		buildMode     = editorExecutable == "build"
		err           error
	)

	// Start the game if the executable or symlink starts with 'f' or 'g'
	if gameMode {
		if _, err := Game(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// Behave like if the "-b" flag was given if the executable name was "build"
	if buildMode {
		buildFlag = true
		slay.ProgName = editorExecutable
	}

	// -r implies -b when no filename is given (release build without opening the editor)
	if releaseBuildFlag && !argsGiven {
		buildFlag = true
	}

	// If -b was given (or the executable is named build), try language-specific builds first (Go,
	// Rust, Zig, etc. based on marker files in the cwd), then fall back to
	// slay for C/C++ projects.
	if buildFlag {
		obuildArgs := args
		if helpFlag {
			obuildArgs = []string{"help"}
		}
		commandName := editorExecutable + " -b"
		if buildMode {
			commandName = "obuild"
		}
		// Only attempt auto-detected non-C/C++ builds when no explicit
		// subcommand was passed (i.e. plain `o -b` / `build`). When the
		// user typed something like `o -b clean` they want slay.
		if !helpFlag && (len(obuildArgs) == 0 || obuildArgs[0] == "build") {
			if attempted, err := tryAutoBuild(); attempted {
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				os.Exit(0)
			}
		}
		if err := runObuild(obuildArgs, commandName); err != nil {
			if err.Error() == "no source files found" {
				fmt.Fprintln(os.Stderr, "no C, C++ or Brim sources found")
			} else {
				fmt.Fprintln(os.Stderr, err)
			}
			os.Exit(1)
		}
		os.Exit(0)
	}

	// If no regular filename is given, check if data is ready at stdin
	if stdinFilename {
		b := parentProcessIs("man")
		parentIsMan = &b
		fnord.stdin = (*parentIsMan || files.DataReadyOnStdin())
	}

	if fnord.stdin {
		// TODO: Use a spinner?
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "could not read from stdin")
			quitMut.Lock()
			defer quitMut.Unlock()
			os.Exit(1)
		}
		// Now stop reading further from stdin
		os.Stdin.Close()

		if lendata := len(data); lendata > 0 {
			fnord.filename = "-"
			fnord.data = data
			fnord.length = lendata
		}
	} else if osudoMode {
		// osudo may exit the program
		sudoers, err := NewSudoers("/etc/sudoers")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		tempPath := sudoers.TempPath()
		fnord.filename, lineNumber, colNumber = FilenameLineColNumber(tempPath, "", "")
		defer func() {
			if err := sudoers.Finalize(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}()
	} else {
		// URLs (http:// or https://) are treated as a special form of
		// "book mode": fetch the page, convert HTML -> Markdown on the
		// fly, and render the result. Doing the URL detection here
		// bypasses FilenameLineColNumber's ":" splitting, which would
		// otherwise mangle the URL on the "https:" prefix.
		if arg0 := pflag.Arg(0); isWebURL(arg0) {
			md, err := fetchURLAsMarkdown(arg0)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				quitMut.Lock()
				defer quitMut.Unlock()
				os.Exit(1)
			}
			// Route the fetched Markdown through the same in-memory
			// path as piped stdin: filename "-" + populated data. The
			// editor treats this as an unsaved buffer so Ctrl-S won't
			// overwrite anything unexpected, and the user can save to
			// a real file from inside Orbiton.
			fnord.filename = "-"
			fnord.data = md
			fnord.length = len(md)
			fnord.stdin = true
			bookModeFlag = true
			// Remember the source URL so Ctrl-R can follow links
			// relative to this page and so the history stack has
			// an anchor to navigate back to.
			bookSetCurrentURL(arg0)
		} else {
			fnord.filename, lineNumber, colNumber = FilenameLineColNumber(arg0, pflag.Arg(1), pflag.Arg(2))
		}
	}

	if searchAndOpenFlag {
		substring := fnord.filename
		matches, err := files.FindFile(substring)
		if err != nil || len(matches) == 0 {
			fmt.Fprintf(os.Stderr, "no file matching the glob %q was found\n", substring)
			os.Exit(1)
		}
		sortGlobMatches(matches, substring)
		fnord.filename = matches[0]
	}

	if editorExecutable == "book" {
		bookModeFlag = true
	}

	if nanoMode && !quickHelpFlag {
		noQuickHelpFlag = true
	}

	// Check if the given filename contains something
	implicitBuild := false
	if fnord.Empty() {

		if fnord.filename == "" {
			if runningAsInit() {
				// As PID 1 (init) with no filename, never try to build or exit;
				// open the file browser on the current directory instead.
				fnord.filename = initBrowseDir()
			} else if buildFlag {
				// When building without a filename, assume the current directory
				fnord.filename = "."
			} else if bookModeFlag {
				fnord.filename = "book.md"
			} else if sourceFile, err := guessMainFileOfDirectory("."); err == nil {
				// No arguments: a source file was found, open it for editing
				fnord.filename = sourceFile
			} else {
				// No source file found: try building the current directory
				buildFlag = true
				implicitBuild = true
				fnord.filename = "."
			}
		}

		// If the filename starts with "~", then expand it
		fnord.ExpandUser()

		// Check if the given filename is not a file, symlink or directory
		if !noApproxMatchFlag {
			if !files.IsFileOrSymlink(fnord.filename) && !files.IsDir(fnord.filename) {
				fnord.filename = approximateFilename(fnord.filename)
			} // !noApproxMatchFlag
		}
	}

	// TODO: Consider if isBookFilename is a good idea outside of booting with PID=1
	if !buildFlag && !catFlag && !fmtFlag && isBookFilename(fnord.filename) {
		bookModeFlag = true
	}

	// Set the terminal title, if the current terminal emulator supports it, and NO_COLOR is not set
	go fnord.SetTitle()

	// If the editor executable has been named "red", use the red/gray theme by default
	theme := themes.NewDefaultTheme()
	syntaxHighlight := true
	if envNoColor {
		theme = themes.NewNoColorDarkBackgroundTheme()
		syntaxHighlight = false
	} else if firstLetterOfExecutable != rune(0) && !osudoMode {
		// Check if the executable starts with a specific letter ('f', 'g', 'p' and 'c' are already checked for)
		specificLetter = true
		switch firstLetterOfExecutable {
		case 'b':
			if editorExecutable == "book" { // book mode
				//bookModeFlag = true // already set to true, above
				break
			}
			// not book mode, but perhaps "borland"
			fallthrough
		case 'e': // borland, ed, edit etc.
			theme = themes.NewDarkBlueEditTheme()
			// TODO: Later, when specificLetter is examined, use either NewEditLightTheme or NewEditDarkTheme
			editTheme = true
		case 'l': // lo, light etc
			theme = themes.NewLitmusTheme()
		case 'r': // rb, ro, rt, red etc.
			theme = themes.NewRedBlackTheme()
		case 's': // s, sw, synthwave etc.
			theme = themes.NewSynthwaveTheme()
		case 't': // t, teal
			theme = themes.NewTealTheme()
		case 'n': // nan, nano
			// Check if "Nano mode" should be set
			nanoMode = strings.HasPrefix(editorExecutable, "na")
		case 'v': // vs, vscode etc
			if !strings.HasPrefix(editorExecutable, "vi") { // vi, vim, visudo etc.
				theme = themes.NewDarkVSTheme()
			}
		default:
			specificLetter = false
		}
	}

	// --book/--book-mode-text/--book-mode-graphical do not force a theme, so cycling out with ctrl-space lands in the user's normal theme

	if catFlag {
		// List the file in a colorful way and quit
		quitCat(&fnord)
	} else if buildFlag {
		msg, err := OnlyBuild(fnord)
		if err != nil {
			if implicitBuild {
				// Build was attempted silently, show the usual message instead
				fmt.Fprintln(os.Stderr, "please provide a filename")
			} else {
				fmt.Fprintln(os.Stderr, err)
			}
			os.Exit(1)
		}
		fmt.Println(msg)
		os.Exit(0)
	} else if fmtFlag {
		// Format the file in place and quit, without initialising a TTY.
		if err := runFmt(fnord); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// This tiny benchmark may also draw colorful squares in some terminal emulators
	imagepreview.CheckSixelSpeed()

	// Initialize the VT100 terminal
	tty, err := vt.NewTTY()
	if err != nil && runningAsInit() {
		// No controlling terminal yet, which is the normal state for a
		// kernel-started PID 1. Claim the console and try again.
		if acquireCTTY() == nil {
			tty, err = vt.NewTTY()
		}
	}
	if err != nil {
		if runningAsInit() {
			// As PID 1 we must not exit. Without a usable terminal, drop to a
			// shell and keep retrying so the machine stays usable.
			for {
				runInitShell()
				if tty, err = vt.NewTTY(); err == nil {
					break
				}
			}
		} else {
			fmt.Fprintln(os.Stderr, err)
			quitMut.Lock()
			defer quitMut.Unlock()
			os.Exit(1)
		}
	}
	defer tty.Close()

	// The editor normally runs once and then the program exits. When running
	// as PID 1 (init), exiting would panic the kernel, so instead of exiting
	// we loop back into the file browser (or a shell) again and again.
	for {
		// Run the main editor loop
		userMessage, nextAction, err := Loop(tty, fnord, lineNumber, colNumber, forceFlag, theme, syntaxHighlight, monitorAndReadOnlyFlag, nanoMode, createDirectoriesFlag, quickHelpFlag, noQuickHelpFlag, escToExitFlag, cycleFilenamesFlag, debugModeFlag)

		// SIGQUIT the parent PID. Useful if being opened repeatedly by a find command.
		stopParent := false
		switch nextAction {
		case megafile.NextFile:
			fmt.Fprintln(os.Stderr, "nextfile")
		case megafile.PreviousFile:
			fmt.Fprintln(os.Stderr, "prevfile")
		case megafile.StopParent:
			// As PID 1 there is no meaningful parent to signal.
			stopParent = !inVTEGUI && !runningAsInit()
		}

		// Remove the terminal title, if the current terminal emulator supports it and if NO_COLOR is not set.
		NoTitle()

		// Clear the current color attribute
		if clearOnQuit.Load() {
			fmt.Print(vt.Stop())
		} else {
			fmt.Print("\n" + vt.Stop())
		}

		// As PID 1 (init): never exit. Report any problem on the console and
		// loop back into the file browser on the current directory. If the
		// terminal has become unusable, fall back to a shell first.
		if runningAsInit() {
			if err != nil && !errors.Is(err, errFileBrowserExit) {
				if userMessage != "" {
					fmt.Fprintln(os.Stderr, userMessage)
				} else {
					fmt.Fprintln(os.Stderr, err)
				}
				runInitShell()
			}
			fnord = FilenameOrData{filename: initBrowseDir()}
			lineNumber, colNumber = LineNumber(0), ColNumber(0)
			continue
		}

		traceComplete() // if building with -tags trace

		// Respond to the error returned from the main loop, if any.
		// A clean file-browser exit is not an error for the user; exit silently.
		if err != nil && !errors.Is(err, errFileBrowserExit) {
			if userMessage != "" {
				quitMessage(tty, userMessage)
			} else {
				quitError(tty, err)
			}
		}
		if stopParent {
			sendParentQuitSignal()
		}
		return
	}
}
