package main

import (
	"fmt"
	"strings"

	"github.com/xyproto/vt"
)

const (
	// macOS-style pico/nano help text
	nanoHelpString1 = " ^G Get Help  ^O Write Out  ^R Read File  ^Y Prev Pg  ^K Cut Text    ^C Cur Pos  "
	nanoHelpString2 = " ^X Exit      ^J Justify    ^W Where Is   ^V Next Pg  ^U UnCut Text  ^T To Spell "
)

var (
	welcomeArt = []string{
		`  *           _____    *     .`,
		`        .--;''     ''';-.`,
		`   .  /  /'            \  \    *`,
		`---=-|-=|-=( oOoOoOo )=-|=-|-=---`,
		`.     \  \,_         _,/  /`,
		`  *    '--.._________..--'    .`,
	}

	welcomeText = "Press ctrl-t for help."

	closeWelcomeText = "Press Esc to close this window."

	quickHelpIntroText = `Quick Help

Orbiton is a text editor and a simple IDE + gdb frontend.

ctrl-s      save
ctrl-q      quit
ctrl-o      open the main menu
ctrl-f      find text, press Tab instead of Return to replace
ctrl-l      go to a line number, letter or percentage
ctrl-u      undo
ctrl-c      copy the current line
ctrl-x      cut the current line
ctrl-v      paste
ctrl-k      delete to the end of the line
ctrl-space  build or export, double press to also run
ctrl-w      format code
esc         go back or redraw the screen`

	ollamaHelpText = "Ollama"

	usageText = `Hotkeys

ctrl-s      to save
ctrl-q      to quit
ctrl-o      to open the command menu
ctrl-b      to build or export (double press to also run)
            cycle book mode, toggle a breakpoint in debug mode
            toggle bold when started directly in book mode
ctrl-space  to build or export (double press to also run)
            to toggle checkboxes in Markdown
            double press in book mode to make a PDF of the book
ctrl-w      for Zig, Rust, V and Go, format with the "... fmt" command
            for C++, format the current file with "clang-format"
            for HTML, format the file with "tidy", for Python: "ruff"
            for Markdown, toggle checkboxes or re-format tables
            for git interactive rebases, cycle the rebase keywords
F1          show this overview of hotkeys (same as ctrl-l and then /)
F2          save (same as ctrl-s)
F3          go to the next search match (same as ctrl-n)
F4          launch the file browser, also available from the ctrl-o menu
F5          build or export (same as ctrl-space), or continue in debug mode
F6          toggle block editing mode, also available from the ctrl-o menu
F7          jump to the next typo
F8          in debug mode, step over (same as F10, which some terminals take)
F9          in debug mode, toggle a breakpoint (same as ctrl-b)
F10         in debug mode, step over (same as ctrl-o)
F11         in debug mode, step out (same as ctrl-f)
F12         go to a definition or include (same as ctrl-g)
            on macOS, the function keys may need to be held together with Fn
ctrl-g      jump to the matching bracket, go to include or definition,
            go back or toggle the status bar
ctrl-r      to open or close a portal. Double press to toggle "wrap when
            typing". For git interactive rebase, cycle keywords.
ctrl-_      insert a symbol by typing in a two letter ViM-style digraph
            see https://raw.githubusercontent.com/xyproto/digraph/main/digraphs.txt
ctrl-a      go to start of text, then start of line and then the previous line
ctrl-e      go to end of line and then the next line
ctrl-n      to scroll down 10 lines or go to the next match if a search is active
            insert a column when in the Markdown table editor
            go to next match when searching, or next typo when spellchecking
ctrl-p      to scroll up 10 lines or go to the previous match
            remove an empty column when in the Markdown table editor
ctrl-k      to delete characters to the end of the line, then delete the line
ctrl-j      to join lines
ctrl-d      to delete a single character
ctrl-t      for C and C++, toggle between the header and implementation,
            for Clojure, evaluate the top-level form via nREPL,
            for Markdown, toggle checkboxes or launch the table editor
            for Agda, insert a symbol,
            for the rest, record and then play back a macro
ctrl-c      to copy the current line, double press to copy the current block
            press thrice to copy the current function
ctrl-v      to paste one line, double press to paste the rest
ctrl-x      to cut the current line, double press to cut the current block
            press thrice to cut the current function
ctrl-u      to undo (ctrl-z is also possible, but may background the application)
ctrl-y      to redo
ctrl-l      to jump to a specific line or letter (press return to jump to the top or bottom)
ctrl-f      to find text. To search and replace, press Tab instead of Return.
            to spellcheck, search for "t", then press ctrl-a to add and ctrl-i to ignore
ctrl-\      to toggle single-line comments for a block of code (or entire function)
ctrl-~      insert the current date and time
ctrl-5      jump to the matching bracket (same as ctrl-])
esc         to go back after having gone to another location or file
            to redraw the screen, clear the last search and clear the current macro

Set NO_COLOR=1 to disable colors.

Flags:
  -c, --copy FILENAME            Copy the given file into the clipboard.
  -p, --paste FILENAME           Paste the contents of the clipboard into the given file.
                                 Combine with -f to overwrite the file.
  -f, --force                    Ignore file locks when opening files.
  -l, --last-command             Output the last used build/format/export command.
  -e, --clear-locks              Clear all file locks and close all portals.
  -m, --monitor FILENAME         Monitor the given file for changes, and open it as read-only.
  -o, --ollama                   Use $OLLAMA$
                                 to explain the function under the cursor.
  -B, --book                     Book mode (for writing prose).
  -T, --book-mode-text           Book mode (text only).
  -G, --book-mode-graphical      Book mode (graphics only, requires Kitty, iTerm2 or Sixel).
  -r, --release                  Build with release instead of debug mode whenever applicable.
  -x, --noapprox                 Disable approximate filename matching.
  -n, --no-cache                 Avoid writing the location history, search history, highscore,
                                 compilation and format command to ` + cacheDirForDoc + `.
  -d, --debug                    Start the editor in debug mode.
  -k, --create-dir               When opening a new file, create directories as needed.
  -s, --digraphs                 List all possible digraphs.
  -t, --list                     List the given file using the red/black theme and quit.
  -i, --input-file FILENAME      Piped to stdin when running programs with ctrl-b.
                                 The default filename is input.txt. Handy for Advent of Code.
  -a, --nano                     Emulate Pico/Nano.
  -q, --quick-help               Always display the quick help pane at start.
  -z, --no-quick-help            Never display the quick help pane at start.
  -g, --glob GLOB                Search for and open the first filename that matches the string.
  -h, --help                     Display this usage information.
  -y, --esc                      Just pressing Esc will exit the program.
  -v, --version                  Display the current version.
  -b, --build                    Try to build the source files in the current directory.

See the man page for more information.

`
)

// Usage prints the text that appears when the --help flag is passed
func Usage() {
	fmt.Println(versionString + " - simple and limited text editor")
	fmt.Print(strings.Replace(usageText, "$OLLAMA$", ollamaHelpText, 1))
}

// DrawNanoHelp will draw a help box for nano hotkeys in the center
func (e *Editor) DrawNanoHelp(c *vt.Canvas, repositionCursorAfterDrawing bool) {
	const (
		maxLines     = 30
		title        = "Orbiton Nano Mode"
		nanoHelpText = `The Orbiton Nano mode is designed to emulate the core functionality
and relative easy-of-use of the UW Pico and GNU Nano editors.

Keyboard hotkeys:

ctrl-g    - display this help
ctrl-o    - save this file as a different filename ("Write Out")
ctrl-r    - insert a file ("Read File")
ctrl-y    - page up ("Prev Pg")
ctrl-v    - page down ("Next Pg")
ctrl-k    - cut this line ("Cut Text")
ctrl-c    - display brief cursor location information ("Cur Pos")
ctrl-x    - quit without saving ("Exit)
ctrl-j    - join this block of text ("Justify")
ctrl-w    - search ("Where Is")
ctrl-q    - search backwards
ctrl-u    - paste ("UnCut Text")
ctrl-t    - jump to the next misspelled English word ("To Spell")
ctrl-/    - go to line
ctrl-s    - save
ctrl-a    - go to the start of the line, start of the text or one line up
            after pressing ctrl-t to find typos, add a word to the dictionary
ctrl-e    - go to the end of line and then to the next line
ctrl-n    - go to the next line, or to the next match if a search is active
ctrl-p    - go to the previous line, or to the next match if a search is active
ctrl-d    - delete a single character
ctrl-f    - move cursor one position forward
ctrl-b    - move cursor one position back
ctrl-l    - refresh the current screen
`
	)

	var (
		minWidth        = 40
		backgroundColor = e.DebugRunningBackground
	)

	// Get the last maxLine lines, and create a string slice
	lines := strings.Split(nanoHelpText, "\n")
	if l := len(lines); l > maxLines {
		lines = lines[l-maxLines:]
	}
	for _, line := range lines {
		if len(line) > minWidth {
			minWidth = len(line) + 5
		}
	}

	// First create a box the size of the entire canvas
	canvasBox := NewCanvasBox(c)
	centerBox := NewBox()
	const marginX = 5
	const marginY = 2
	centerBox.FillWithMargins(canvasBox, marginX, marginY)
	centerBox.Y--

	// Then create a list box
	listBox := NewBox()
	listBox.FillWithMargins(centerBox, 2, 2)

	// Get the current theme for the stdout box
	bt := e.NewBoxTheme()
	bt.Background = &backgroundColor
	bt.UpperEdge = bt.LowerEdge

	e.DrawBox(bt, c, centerBox)

	e.DrawTitle(bt, c, centerBox, title, true)

	e.DrawList(bt, c, listBox, lines, -1)

	// Blit
	c.HideCursorAndDraw()

	// Reposition the cursor
	if repositionCursorAfterDrawing {
		e.EnableAndPlaceCursor(c)
	}
}

// DrawHotkeyOverview shows an overview of Orbiton hotkeys
func (e *Editor) DrawHotkeyOverview(tty *vt.TTY, c *vt.Canvas, status *StatusBar, repositionCursorAfterDrawing bool) {
	const title = "Hotkey overview"

	// Extracting hotkey information from usageText
	startIndex := strings.Index(usageText, "Hotkeys")
	if startIndex == -1 {
		return
	}
	endIndex := strings.Index(usageText, "Set NO_COLOR=1")
	if endIndex == -1 {
		return
	}
	hotkeyInfo := usageText[startIndex:endIndex]

	// Split the hotkeyInfo into lines
	hotkeyLines := strings.Split(hotkeyInfo, "\n")

	// Calculate the box width and height as 80% of the canvas height
	pageWidth := int(float64(c.Width()) * 0.8)
	pageHeight := int(float64(c.Height()) * 0.8)

	longestLine := 0
	for _, line := range hotkeyLines {
		longestLine = max(longestLine, int(ulen(line)))
	}
	pageWidth = max(pageWidth, min(longestLine+10, int(c.Width())-1))
	if maxLineLen := pageWidth - 10; maxLineLen > 0 && longestLine > maxLineLen {
		for i, line := range hotkeyLines {
			if runes := []rune(line); len(runes) > maxLineLen {
				hotkeyLines[i] = string(runes[:maxLineLen])
			}
		}
	}

	// Create pages of text
	var pages []Page
	for i := 0; i < len(hotkeyLines); i += pageHeight {
		end := min(i+pageHeight, len(hotkeyLines))
		pages = append(pages, Page{Lines: hotkeyLines[i:end]})
	}

	// TODO: Clean up the following block of code, remove reduntant lines!
	canvasBox := NewCanvasBox(c)
	centerBox := NewBox()
	const marginX = 5
	const marginY = 2
	centerBox.FillWithMargins(canvasBox, marginX, marginY)
	centerBox.Y--
	centerBox.W = pageWidth
	centerBox.H = pageHeight + 6
	scrollableTextBox := NewScrollableTextBox(pages)
	scrollableTextBox.FillWithMargins(centerBox, 4, 4)
	boxTheme := e.NewBoxTheme()
	boxTheme.Foreground = &e.TableColor
	boxTheme.Background = &e.NanoHelpBackground
	surroundingBox := *(scrollableTextBox.Box)
	surroundingBox.X -= 2
	surroundingBox.Y -= 2
	surroundingBox.W += 2
	surroundingBox.H += 4

	for {
		// Draw the current page
		e.DrawBox(boxTheme, c, &surroundingBox)
		e.DrawTitle(boxTheme, c, &surroundingBox, title, true)
		if len(pages) > 1 {
			status.SetMessage("Press Space to view the next page. Press q or Esc to close.")
			status.Show(c, e)
		} else {
			status.SetMessage("Press Esc or q to close.")
			status.Show(c, e)
		}
		e.DrawScrollableText(boxTheme, c, scrollableTextBox)
		c.HideCursorAndDraw()

		// Wait for a keypress
		key := tty.ReadKey()
		switch key {
		case " ": // Space key to go to next page
			scrollableTextBox.NextPage()
		case "c:13", "c:17", "c:27", "q": // return, ctrl-q, esc or q
			goto endOfLoop
		case "↓", "j", "c:14": // down, j or ctrl-n
			scrollableTextBox.NextPage()
		case "↑", "k", "c:16": // up, k or ctrl-p
			scrollableTextBox.PrevPage()
		}
	}

endOfLoop:

	// Reposition the cursor
	if repositionCursorAfterDrawing {
		e.EnableAndPlaceCursor(c)
	}
}
