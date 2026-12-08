package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"github.com/xyproto/mode"
	"github.com/xyproto/syntax"
	"github.com/xyproto/vt"
)

type (
	// Kind is a type alias for syntax.Kind.
	Kind = syntax.Kind
	// TextConfig is a type alias for syntax.TextConfig.
	TextConfig = syntax.TextConfig
	// Option is a type alias for syntax.Option.
	Option = syntax.Option
)

// Supported highlighting kinds (aliases for syntax constants).
const (
	Whitespace    = syntax.Whitespace
	AndOr         = syntax.AndOr
	AngleBracket  = syntax.AngleBracket
	AssemblyEnd   = syntax.AssemblyEnd
	Class         = syntax.Class
	Comment       = syntax.Comment
	Decimal       = syntax.Decimal
	Dollar        = syntax.Dollar
	Literal       = syntax.Literal
	Keyword       = syntax.Keyword
	Mut           = syntax.Mut
	Plaintext     = syntax.Plaintext
	Private       = syntax.Private
	Protected     = syntax.Protected
	Public        = syntax.Public
	Punctuation   = syntax.Punctuation
	Self          = syntax.Self
	Star          = syntax.Star
	Static        = syntax.Static
	String        = syntax.String
	Tag           = syntax.Tag
	TextAttrName  = syntax.TextAttrName
	TextAttrValue = syntax.TextAttrValue
	TextTag       = syntax.TextTag
	Type          = syntax.Type
	CurlyBracket  = syntax.CurlyBracket
	IncludeSystem = syntax.IncludeSystem
)

var (
	runeReplacements = map[bool][]rune{
		false: { // > ASCII
			'¿', // control sequence characters (could also use '?')
			'.', // wrap marker
			'…', // ellipsis
		},
		true: { // useASCII
			'?', // control sequence characters
			'.', // wrap marker
			'~', // ellipsis replacement
		},
	}
	controlRuneReplacement = runeReplacements[useASCII][0]
	wrapMarkerRune         = runeReplacements[useASCII][1]
	ellipsisRune           = runeReplacements[useASCII][2]

	colorTagRegex = regexp.MustCompile(`<([a-nA-Np-zP-Z]\w+)>`) // not starting with "o"
	tout          = vt.New()
	resizeMut     sync.RWMutex // locked when the terminal emulator is being resized

	// AsText delegates to syntax.AsText, using the current syntax.DefaultTextConfig.
	AsText = syntax.AsText
)

// writeRuneOfWidth writes r at x, y, taking up rw cells. x+rw-1 must be within the canvas.
// A wide rune that is only given one cell makes the drawn line too wide, which makes it wrap.
func writeRuneOfWidth(c *vt.Canvas, x, y uint, fg, bgb vt.AttributeColor, r rune, rw int) {
	if rw == 2 {
		c.WriteWideRuneB(x, y, fg, bgb, r)
		return
	}
	c.WriteRuneB(x, y, fg, bgb, r)
}

// WriteLines will draw editor lines from "fromline" to and up to "toline" to the canvas, at cx, cy
func (e *Editor) WriteLines(c *vt.Canvas, fromline, toline LineIndex, cx, cy uint, shouldHighlightNow, hideCursorWhenDrawing bool) {
	// TODO: Use a channel for queuing up calls to the package to avoid race conditions

	// TODO: Refactor this function
	var (
		match                              bool
		arrowBeforeCommentMarker           bool
		inListItem                         bool
		inCodeBlock                        bool // used when highlighting Doc, Markdown, Python, Nim, Mojo or Starlark
		inShaderString                     bool // used when highlighting shader code in Go backtick strings
		ok                                 bool
		codeBlockFound                     bool
		foundDocstringMarker               bool
		doneHighlighting                   = true
		hasSearchTerm                      = len(e.searchTerm) > 0
		searchCaseInsensitive              = hasSearchTerm && !e.ProgrammingLanguage()
		ignoreSingleQuotes                 = e.ignoreSingleQuotes()
		numLinesToDraw                     int
		runeIndex                          int
		length                             int
		counter                            int
		i                                  int
		thisLineParCount, thisLineBraCount int
		parCountBeforeThisLine             int
		braCountBeforeThisLine             int
		doubleSemiCount                    int
		matchForAnotherN                   int
		untilNextJumpLetter                int
		arrowIndex                         int
		commentIndex                       int
		k                                  int
		lineRuneCount                      uint
		yp, xp                             uint
		tx, ty                             uint
		cw                                 uint
		marker                             string
		line                               string
		screenLine                         string
		trimmedLine                        string
		highlighted                        string
		stringWithTags                     string
		commentColorName                   string
		otherCommentMarker                 string
		commentMarkerString                string
		theRestString                      string
		coloredString                      string
		tabString                          = strings.Repeat(" ", e.indentation.PerTab)
		singleLineCommentMarker            = e.SingleLineCommentMarker()
		letter                             rune
		err                                error
		listItemRecord                     []bool
		textWithTags                       []byte
		newTextWithTags                    []byte
		theRestWithTags                    []byte
		commentMarkers                     = []string{"//", "/*", "(*", "{-"}
		parts                              []string
		li                                 LineIndex
		y                                  LineIndex
		offsetY                            LineIndex
		fg                                 vt.AttributeColor
		dottedLineColor                    vt.AttributeColor
		bg                                 vt.AttributeColor = e.Background.Background()
		ra, ra2                            vt.CharAttribute
		searchTermRunes                    = []rune(e.searchTerm) // Search term highlighting
		runesAndAttributes                 []vt.CharAttribute
		q                                  *QuoteState
		escapeFunction                     = Escape
		unEscapeFunction                   = UnEscape
		rw                                 int // rune width
		yesNoReplacer                      = strings.NewReplacer("<lightgreen>yes<", "<lightyellow>yes<", "<lightred>no<", "<lightyellow>no<")
		commentReplacer                    = strings.NewReplacer("<"+e.Comment+">", "<"+e.Plaintext+">", "</"+e.Comment+">", "</"+e.Plaintext+">")
		shaderLines                        map[LineIndex]bool // lines in shader string blocks (C/C++)
	)

	// If the terminal emulator is being resized, then wait a bit
	resizeMut.Lock()
	defer resizeMut.Unlock()

	if hideCursorWhenDrawing {
		c.HideCursor()
		defer c.ShowCursor()
	}

	cw = c.Width()
	if fromline >= toline {
		return // errors.New("fromline >= toline in WriteLines")
	}
	numLinesToDraw = int(toline - fromline) // Number of lines available on the canvas for drawing
	offsetY = fromline

	// logf("numlines: %d offsetY %d\n", numlines, offsetY)

	dottedLineColor = e.Theme.SearchHighlight
	if e.wrapWhenTyping {
		dottedLineColor = e.Theme.StatusForeground
	}

	// Invalidate the highlight cache if the editor mode has changed
	if e.hlCache != nil {
		e.hlCache.CheckMode(e.mode)
	}

	switch e.mode {
	// If in Markdown mode, figure out the current state of block quotes
	case mode.ASCIIDoc, mode.Markdown, mode.ReStructured, mode.SCDoc:
		// Figure out if "fromline" is within a markdown code block or not.
		// Use the highlight cache to avoid scanning from line 0 every time.
		startLine := LineIndex(0)
		if e.hlCache != nil {
			if cached, cachedLine, ok := e.hlCache.GetCodeBlock(fromline); ok {
				inCodeBlock = cached
				startLine = cachedLine
			}
		}
		for li = startLine; li < fromline; li++ {
			if e.hlCache != nil && li > 0 && li%highlightCacheInterval == 0 && li > startLine {
				e.hlCache.PutCodeBlock(li, inCodeBlock)
			}
			trimmedLine = strings.TrimSpace(e.Line(li))
			// Check if the trimmed line starts with ~~~ or ```
			if strings.HasPrefix(trimmedLine, "~~~") || strings.HasPrefix(trimmedLine, "```") {
				if len(trimmedLine) > 3 && unicode.IsLetter([]rune(trimmedLine)[3]) {
					// If ~~~ or ``` is immediately followed by a letter, it is the start of a code block
					inCodeBlock = true
				} else if len(trimmedLine) > 4 && trimmedLine[3] == ' ' && unicode.IsLetter([]rune(trimmedLine)[4]) {
					// If ~~~ or ``` is immediately followed by a space and then a letter, it is the start of a code block
					inCodeBlock = true
				} else {
					// Toggle the flag for if we're in a code block or not
					inCodeBlock = !inCodeBlock
				}
			} else if strings.HasSuffix(trimmedLine, "~~~") || strings.HasSuffix(trimmedLine, "```") {
				// Check if the trimmed line ends with ~~~ or ```
				// Toggle the flag for if we're in a code block or not
				inCodeBlock = !inCodeBlock
			}
		}
	case mode.Mojo, mode.Nim, mode.Python, mode.Starlark:
		// Figure out if "fromline" is within a Python/Nim docstring or not.
		// Use the highlight cache to avoid scanning from line 0 every time.
		startLine := LineIndex(0)
		if e.hlCache != nil {
			if cached, cachedLine, ok := e.hlCache.GetCodeBlock(fromline); ok {
				inCodeBlock = cached
				startLine = cachedLine
			}
		}
		for li = startLine; li < fromline; li++ {
			if e.hlCache != nil && li > 0 && li%highlightCacheInterval == 0 && li > startLine {
				e.hlCache.PutCodeBlock(li, inCodeBlock)
			}
			line = e.Line(li)
			trimmedLine = strings.TrimSpace(line)
			inCodeBlock, _ = checkMultiLineString(trimmedLine, inCodeBlock)
		}
	}

	// Figure out if "fromline" is within a shader string block
	if canHaveShaderStrings(e.mode) {
		switch e.mode {
		case mode.Go, mode.Odin:
			// For Go and Odin, track backtick state and detect GLSL within backtick strings.
			// Use the highlight cache to avoid scanning from line 0 every time.
			inBacktick := false
			startLine := LineIndex(0)
			if e.hlCache != nil {
				if cached, cachedLine, ok := e.hlCache.GetBacktick(fromline); ok {
					inBacktick = cached
					startLine = cachedLine
				}
			}
			for li = startLine; li < fromline; li++ {
				if e.hlCache != nil && li > 0 && li%highlightCacheInterval == 0 && li > startLine {
					e.hlCache.PutBacktick(li, inBacktick)
				}
				trimmedLine = strings.TrimSpace(e.Line(li))
				btCount := strings.Count(trimmedLine, "`")
				if btCount%2 != 0 {
					inBacktick = !inBacktick
					if !inBacktick {
						inShaderString = false
					}
				}
				if inBacktick && hasGLSLContent(trimmedLine) {
					inShaderString = true
				}
			}
		case mode.ObjectPascal:
			shaderLines = e.pascalShaderStringLines(0, toline)
		case mode.Zig:
			shaderLines = e.zigShaderStringLines(0, toline)
		case mode.Rust:
			shaderLines = e.rustShaderStringLines(0, toline)
		default:
			// For C/C++/ObjC/Arduino, pre-compute which lines are in shader string blocks.
			// This scans from 0 to toline to handle blocks that start before the visible area.
			shaderLines = e.shaderStringLines(0, toline)
		}
	}

	q, err = NewQuoteState(singleLineCommentMarker, e.mode, ignoreSingleQuotes)
	if err != nil {
		return // err
	}

	// Determine the starting line for the QuoteState scan using the cache
	qStartLine := LineIndex(0)
	if e.hlCache != nil {
		if cached, cachedLine, ok := e.hlCache.GetQuote(offsetY); ok {
			*q = cached
			qStartLine = cachedLine
		}
	}

	if e.mode != mode.Vim {
		// Loop from the nearest cache checkpoint up to the offset to determine the current multi-line state
		for li = qStartLine; li < offsetY; li++ {
			if e.hlCache != nil && li > 0 && li%highlightCacheInterval == 0 && li > qStartLine {
				e.hlCache.PutQuote(li, *q)
			}
			trimmedLine = strings.TrimSpace(e.Line(li))
			q.Process(trimmedLine)
		}
	} else { // Special case for ViM
		for li = qStartLine; li < offsetY; li++ {
			if e.hlCache != nil && li > 0 && li%highlightCacheInterval == 0 && li > qStartLine {
				e.hlCache.PutQuote(li, *q)
			}
			trimmedLine = strings.TrimSpace(e.Line(li))
			if strings.HasPrefix(trimmedLine, "\"") {
				q.hasSingleLineComment = true
				q.startedMultiLineString = false
				q.stoppedMultiLineComment = false
				q.backtick = 0
				q.doubleQuote = 0
				q.singleQuote = 0
				continue
			}
			q.Process(trimmedLine)
		}
	}
	// q should now contain the current quote state

	if e.mode == mode.Make || e.mode == mode.Just || isShell(e.mode) || e.mode == mode.Docker {
		escapeFunction = ShEscape
		unEscapeFunction = ShUnEscape
	}

	highlightCurrentLine := false
	debugCurrentLine := false

	// buffer for extracting char attributes from strings with terminal codes (will be expanded if it's too small)
	cc := make([]vt.CharAttribute, 256)

	// Find the matching { or } for the cursor position, if any
	var (
		hasCurlyMatch          bool
		cursorDataYForCurly    LineIndex
		cursorDisplayXForCurly int
		matchCurlyDataY        LineIndex
		matchCurlyDisplayX     int
		matchingCurlyColor     vt.AttributeColor
	)
	if shouldHighlightNow && len(e.RainbowParenColors) > 0 {
		matchingCurlyColor = e.RainbowParenColors[len(e.RainbowParenColors)-1]
		if cursorDataX, err := e.DataX(); err == nil {
			cursorDataYForCurly = e.DataY()
			if mDataY, mDataX, ok := e.findMatchingCurly(cursorDataYForCurly, cursorDataX); ok {
				hasCurlyMatch = true
				matchCurlyDataY = mDataY
				matchCurlyDisplayX = rawToDisplayCol(e.lines[int(mDataY)], mDataX, e.indentation.PerTab)
				e.pos.mut.RLock()
				cursorDisplayXForCurly = e.pos.sx + e.pos.offsetX
				e.pos.mut.RUnlock()
			}
		}
	}

	// Loop from 0 to numlines (used as y+offset in the loop) to draw the text
	for y = LineIndex(0); y < LineIndex(numLinesToDraw); y++ {

		highlightCurrentLine = shouldHighlightNow && int(y) == e.pos.sy
		debugCurrentLine = e.debugMode && e.debugLine.Load() >= 0 && LineIndex(y+offsetY) == LineIndex(e.debugLine.Load())

		lineRuneCount = 0 // per line rune counter, for drawing spaces afterwards

		line = trimRightSpace(e.Line(LineIndex(y + offsetY)))

		// already trimmed right, just trim left
		trimmedLine = strings.TrimLeftFunc(line, unicode.IsSpace)

		// expand tabs
		line = strings.ReplaceAll(line, "\t", tabString)

		if e.syntaxHighlight && !envNoColor {
			// Output a syntax highlighted line. Escape any tags in the input line.
			// textWithTags must be unescaped if there is not an error.
			if textWithTags, err = AsText([]byte(escapeFunction(line)), e.mode); err != nil {
				// Only output the line up to the width of the canvas
				screenLine = e.ChopLine(line, int(cw))
				// TODO: Check if just "fmt.Print" works here, for several terminal emulators
				fmt.Println(screenLine)
				lineRuneCount += uint(runewidth.StringWidth(screenLine))
			} else {
				switch e.mode {
				case mode.Email, mode.Git:
					coloredString = e.gitHighlight(line)
				case mode.ManPage:
					coloredString = e.manPageHighlight(line, y == 0, int(y+1) == numLinesToDraw)
				case mode.ReStructured:
					prevLine := ""
					nextLine := ""
					if li := LineIndex(y + offsetY - 1); li >= 0 {
						prevLine = e.Line(li)
					}
					if li := LineIndex(y + offsetY + 1); int(li) < e.Len() {
						nextLine = e.Line(li)
					}
					if highlighted, ok, codeBlockFound = e.rstHighlight(line, inCodeBlock, prevLine, nextLine); ok {
						coloredString = highlighted
						if codeBlockFound {
							inCodeBlock = !inCodeBlock
						}
					} else {
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
					listItemRecord = append(listItemRecord, rstListItem(line))
				case mode.ASCIIDoc, mode.Markdown, mode.SCDoc:
					if highlighted, ok, codeBlockFound = e.markdownHighlight(line, inCodeBlock, listItemRecord, &inListItem); ok {
						coloredString = highlighted
						if codeBlockFound {
							inCodeBlock = !inCodeBlock
						}
					} else {
						// Syntax highlight the line if it's not picked up by the markdownHighlight function
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
					// If this is a list item, store true in "prevLineIsListItem"
					listItemRecord = append(listItemRecord, isListItem(line))
				case mode.Nim, mode.Mojo, mode.Python, mode.Starlark:
					trimmedLine = strings.TrimSpace(line)
					foundDocstringMarker = false

					inCodeBlock, foundDocstringMarker = checkMultiLineString(trimmedLine, inCodeBlock)

					if inCodeBlock || foundDocstringMarker {
						// Purple
						coloredString = unEscapeFunction(e.MultiLineString.Start(line))
					} else {
						// Regular highlight
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.Config, mode.CMake, mode.HCL, mode.JSON, mode.Ini, mode.FSTAB, mode.Nix, mode.TOML, mode.YAML:
					if !strings.HasPrefix(trimmedLine, singleLineCommentMarker) && (strings.Contains(trimmedLine, "/*") || strings.HasSuffix(trimmedLine, "*/")) {
						// No highlight
						coloredString = line
					} else if (e.mode == mode.Ini || e.mode == mode.Config || e.mode == mode.FSTAB || e.mode == mode.Nix) && strings.HasPrefix(trimmedLine, ";") {
						// Commented out
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else if strings.HasPrefix(trimmedLine, "> ") {
						// If there is a } underneath and typing }, don't dedent, keep it at the same level!
						coloredString = unEscapeFunction(e.MultiLineString.Start(line))
					} else if strings.Contains(trimmedLine, ":"+singleLineCommentMarker) {
						// If the line contains "://", then don't let the syntax package highlight it as a comment, by removing the gray color
						stringWithTags = commentReplacer.Replace(string(textWithTags))
						coloredString = unEscapeFunction(tout.DarkTags(yesNoReplacer.Replace(stringWithTags)))
					} else {
						// Regular highlight + highlight yes and no in blue when using the default color scheme
						// TODO: Modify (and rewrite) the syntax package instead.
						coloredString = unEscapeFunction(tout.DarkTags(yesNoReplacer.Replace(string(textWithTags))))
					}
				case mode.Zig:
					trimmedLine = strings.TrimSpace(line)
					// Handle doc comments (starting with ///)
					// and multi-line strings (starting with \\)
					if strings.HasPrefix(trimmedLine, "///") {
						coloredString = unEscapeFunction(e.MultiLineString.Start(line))
					} else if strings.HasPrefix(trimmedLine, `\\`) {
						// Check if this is a shader string line
						if shaderLines[y+offsetY] {
							if cs := e.highlightShaderInZigString(line); cs != "" {
								coloredString = cs
							} else {
								coloredString = unEscapeFunction(e.MultiLineString.Start(line))
							}
						} else {
							coloredString = unEscapeFunction(e.MultiLineString.Start(line))
						}
					} else {
						// Regular highlight
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.ABC, mode.Lilypond, mode.Perl, mode.Prolog:
					trimmedLine = strings.TrimSpace(line)
					if strings.HasPrefix(trimmedLine, "%") && !(e.mode == mode.ABC && strings.HasPrefix(trimmedLine, "%%")) {
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else if strings.HasPrefix(line, " ") && len(trimmedLine) > 0 && unicode.IsUpper([]rune(trimmedLine)[0]) {
						coloredString = unEscapeFunction(e.Foreground.Start(line))
					} else {
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.Bat:
					trimmedLine = strings.TrimSpace(line)
					// In DOS batch files, ":" can be used both for labels and for single-line comments
					if strings.HasPrefix(trimmedLine, "@rem") || strings.HasPrefix(trimmedLine, "rem") || strings.HasPrefix(trimmedLine, ":") {
						// Handle single line comments
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else {
						// Regular highlight
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.Ada, mode.Agda, mode.Elm, mode.Garnet, mode.Haskell, mode.Lua, mode.Nmap, mode.SQL, mode.Teal, mode.Terra, mode.Tim: // not for OCaml and Standard ML
					trimmedLine = strings.TrimSpace(line)
					if strings.HasPrefix(trimmedLine, "--") {
						// Handle single line comments
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else if e.mode == mode.Lua && strings.Contains(line, "--") {
						// Inline Lua comment, e.g. "local x = 42 -- set x to 42"
						parts := strings.SplitN(line, "--", 2)
						// Highlight the code portion before the comment
						if newTextWithTags, err = AsText([]byte(escapeFunction(parts[0])), e.mode); err != nil {
							coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
						} else {
							// Append the comment portion highlighted as a comment
							coloredString = unEscapeFunction(tout.DarkTags(string(newTextWithTags)) +
								e.MultiLineComment.Start("--"+parts[1]))
						}
					} else if strings.HasPrefix(trimmedLine, "{-") && strings.HasSuffix(trimmedLine, "-}") {
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else if strings.Contains(trimmedLine, "->") {
						coloredString = unEscapeFunction(tout.DarkTags(e.ArrowReplace(string(textWithTags))))
					} else {
						// Regular highlight
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.Amber:
					trimmedLine = strings.TrimSpace(line)
					if strings.HasPrefix(trimmedLine, "!!") {
						// Handle single line comments
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else {
						// Regular highlight
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.StandardML, mode.OCaml:
					trimmedLine = strings.TrimSpace(line)
					if strings.HasPrefix(trimmedLine, "(*") && strings.HasSuffix(trimmedLine, "*)") {
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else if strings.Contains(trimmedLine, "->") {
						coloredString = unEscapeFunction(tout.DarkTags(e.ArrowReplace(string(textWithTags))))
					} else {
						doneHighlighting = false
						break
					}
				case mode.Nroff:
					trimmedLine = strings.TrimSpace(line)
					if strings.HasPrefix(trimmedLine, `.\"`) {
						// Handle single line comments
						coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
					} else {
						// Regular highlight
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					}
				case mode.Log:
					coloredString = vt.Colorize(line)
				case mode.Lisp, mode.Clojure:
					q.singleQuote = 0
					// Special case for Lisp single-line comments
					trimmedLine = strings.TrimSpace(line)
					if doubleSemiCount = strings.Count(trimmedLine, ";;"); doubleSemiCount > 0 {
						// Color the line with the same color as for multiLine comments
						if strings.HasPrefix(trimmedLine, ";") {
							coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
						} else if doubleSemiCount == 1 {
							parts = strings.SplitN(line, ";;", 2)
							if newTextWithTags, err = AsText([]byte(escapeFunction(parts[0])), e.mode); err != nil {
								coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
							} else {
								coloredString = unEscapeFunction(tout.DarkTags(string(newTextWithTags)) + e.MultiLineComment.Get(";;"+parts[1]))
							}
						} else if strings.Count(trimmedLine, ";") == 1 {
							parts = strings.SplitN(line, ";", 2)
							if newTextWithTags, err = AsText([]byte(escapeFunction(parts[0])), e.mode); err != nil {
								coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
							} else {
								coloredString = unEscapeFunction(tout.DarkTags(string(newTextWithTags)) + e.MultiLineComment.Start(";"+parts[1]))
							}
						}
						doneHighlighting = true
						break
					}
					doneHighlighting = false
				case mode.Vim:
					// Special case for ViM single-line comments
					trimmedLine = strings.TrimSpace(line)
					if strings.Count(trimmedLine, "\"") == 1 {
						// Color the line with the same color as for multiLine comments
						if strings.HasPrefix(trimmedLine, "\"") {
							coloredString = unEscapeFunction(e.MultiLineComment.Start(line))
						} else {
							parts = strings.SplitN(line, "\"", 2)
							if newTextWithTags, err = AsText([]byte(escapeFunction(parts[0])), e.mode); err != nil {
								coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
							} else {
								coloredString = unEscapeFunction(tout.DarkTags(string(newTextWithTags)) + e.MultiLineComment.Start("\""+parts[1]))
							}
						}
						break
					}
					fallthrough
				default:
					doneHighlighting = false
				}

				if !doneHighlighting {

					// C, C++, Go, Rust etc

					trimmedLine = strings.TrimSpace(line)
					q.Process(trimmedLine)

					// For Go/Odin, reset shader state when not inside a backtick string
					if (e.mode == mode.Go || e.mode == mode.Odin) && q.backtick == 0 {
						inShaderString = false
					}

					// logf("%s -[ %d ]-->\n\t%s\n", trimmedLine, addedPar, q.String())

					switch {
					case (e.mode == mode.Nim || e.mode == mode.Mojo || e.mode == mode.Python || e.mode == mode.Starlark) && q.startedMultiLineString:
						// Python docstring
						coloredString = unEscapeFunction(e.MultiLineString.Get(line))
					case (e.mode == mode.Arduino || e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp || e.mode == mode.ObjC || e.mode == mode.Shader || e.mode == mode.Make || e.mode == mode.Just) && !q.multiLineComment && (strings.HasPrefix(trimmedLine, "#if") || strings.HasPrefix(trimmedLine, "#else") || strings.HasPrefix(trimmedLine, "#elseif") || strings.HasPrefix(trimmedLine, "#endif") || strings.HasPrefix(trimmedLine, "#elif") || strings.HasPrefix(trimmedLine, "#define") || strings.HasPrefix(trimmedLine, "#pragma")):
						coloredString = unEscapeFunction(e.MultiLineString.Get(line))
					case !isShell(e.mode) && e.mode != mode.Docker && e.mode != mode.Make && e.mode != mode.Just && !strings.HasPrefix(trimmedLine, singleLineCommentMarker) && strings.HasSuffix(trimmedLine, "*/") && !strings.Contains(trimmedLine, "/*"):
						coloredString = unEscapeFunction(e.MultiLineComment.Get(line))
					case (e.mode == mode.StandardML || e.mode == mode.OCaml || e.mode == mode.ObjectPascal) && (!strings.HasPrefix(trimmedLine, singleLineCommentMarker) && strings.HasSuffix(trimmedLine, "*)") && !strings.Contains(trimmedLine, "(*")):
						coloredString = unEscapeFunction(e.MultiLineComment.Get(line))
					case (e.mode == mode.Elm || e.mode == mode.Haskell || e.mode == mode.Tim) && (!strings.HasPrefix(trimmedLine, singleLineCommentMarker) && strings.HasSuffix(trimmedLine, "-}") && !strings.Contains(trimmedLine, "{-") || q.multiLineComment):
						coloredString = unEscapeFunction(e.MultiLineComment.Get(line))
					case !isShell(e.mode) && e.mode != mode.Docker && e.mode != mode.Make && e.mode != mode.Just && !strings.HasPrefix(trimmedLine, singleLineCommentMarker) && strings.LastIndex(trimmedLine, "/*") > strings.LastIndex(trimmedLine, "*/"):
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					case (e.mode == mode.StandardML || e.mode == mode.OCaml || e.mode == mode.ObjectPascal) && !strings.HasPrefix(trimmedLine, singleLineCommentMarker) && strings.LastIndex(trimmedLine, "(*") > strings.LastIndex(trimmedLine, "*)"):
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					case (e.mode == mode.Elm || e.mode == mode.Haskell || e.mode == mode.Tim) && (!strings.HasPrefix(trimmedLine, singleLineCommentMarker) && strings.LastIndex(trimmedLine, "{-") > strings.LastIndex(trimmedLine, "-}") || q.multiLineComment):
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					case q.containsMultiLineComments:
						if e.mode == mode.HTML || e.mode == mode.XML {
							coloredString = unEscapeFunction(e.MultiLineComment.Get(line))
						} else {
							coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
						}
					case !isShell(e.mode) && e.mode != mode.Docker && e.mode != mode.FSTAB && e.mode != mode.Nix && e.mode != mode.Make && e.mode != mode.Just && !strings.HasPrefix(trimmedLine, singleLineCommentMarker) && (q.multiLineComment || q.stoppedMultiLineComment) && !strings.Contains(line, "\"/*") && !strings.Contains(line, "*/\"") && !strings.Contains(line, "\"(*") && !strings.Contains(line, "*)\"") && !strings.HasPrefix(trimmedLine, "#") && !strings.HasPrefix(trimmedLine, "//"):
						// In the middle of a multi-line comment
						coloredString = unEscapeFunction(e.MultiLineComment.Get(line))
					case q.hasSingleLineComment || q.stoppedMultiLineComment:
						// Fix for interpreting URLs in shell scripts as single line comments
						if singleLineCommentMarker != "//" {
							commentColorName = e.Comment
							textWithTags = bytes.ReplaceAll(textWithTags, []byte(":<off><"+commentColorName+">//"), []byte("://"))
							textWithTags = bytes.ReplaceAll(textWithTags, []byte(" "+singleLineCommentMarker), []byte(" <"+commentColorName+">"+singleLineCommentMarker))
						}
						// A single line comment (the syntax module did the highlighting)
						coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
					case !q.startedMultiLineString && q.backtick > 0:
						// A multi-line string (check for embedded shader code in Go/Odin)
						if e.mode == mode.Go || e.mode == mode.Odin {
							if hasGLSLContent(trimmedLine) {
								inShaderString = true
							}
							if inShaderString {
								if cs := e.highlightShaderInBacktickString(line); cs != "" {
									coloredString = cs
								} else {
									coloredString = unEscapeFunction(e.MultiLineString.Get(line))
								}
							} else {
								coloredString = unEscapeFunction(e.MultiLineString.Get(line))
							}
						} else {
							coloredString = unEscapeFunction(e.MultiLineString.Get(line))
						}
					case shaderLines[y+offsetY] && !q.multiLineComment && !q.hasSingleLineComment && isCStringLiteral(trimmedLine):
						// Shader code embedded in a C/C++/Rust string literal
						if cs := e.highlightShaderInCString(line, trimmedLine); cs != "" {
							coloredString = cs
						} else {
							coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
						}
					case e.mode == mode.ObjectPascal && shaderLines[y+offsetY] && !q.multiLineComment && !q.hasSingleLineComment && isPascalShaderStringLine(trimmedLine):
						// Shader code embedded in an Object Pascal string literal
						if cs := e.highlightShaderInPascalString(line); cs != "" {
							coloredString = cs
						} else {
							coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
						}
					case (e.mode != mode.HTML && e.mode != mode.XML && e.mode != mode.Markdown && e.mode != mode.ReStructured && e.mode != mode.Make && e.mode != mode.Just && e.mode != mode.Blank && e.mode != mode.Tim) && strings.Contains(line, "->"):
						// NOTE that if two color tags are placed after each other, they may cause blinking. Remember to turn <off> each color.
						coloredString = unEscapeFunction(tout.DarkTags(e.ArrowReplace(string(textWithTags))))
					default:
						// Regular code, may contain a comment at the end
						if strings.Contains(line, "://") {
							coloredString = unEscapeFunction(tout.DarkTags(e.replaceColorTagsInURL(string(textWithTags))))
						} else {
							coloredString = unEscapeFunction(tout.DarkTags(string(textWithTags)))
						}
					}

					// Do not color lines gray if they start with "#" and are not in a multiline comment and the current single line comment marker is "//"
					otherCommentMarker = "#"
					if singleLineCommentMarker == "#" {
						otherCommentMarker = "//"
					}
					if strings.HasPrefix(trimmedLine, otherCommentMarker) && !q.containsMultiLineComments && strings.HasPrefix(strings.TrimSpace(string(textWithTags)), "<"+e.Comment+">") {
						parts = strings.SplitN(line, otherCommentMarker, 2)
						commentMarkerString = tout.DarkTags(parts[0] + "<" + e.Dollar + ">" + otherCommentMarker + "<off>")
						theRestString = tout.DarkTags(parts[1])
						if theRestWithTags, err = AsText([]byte(escapeFunction(parts[1])), e.mode); err == nil {
							theRestString = tout.DarkTags(string(theRestWithTags))
						}
						coloredString = unEscapeFunction(commentMarkerString + theRestString)
					}

					// Take an extra pass on coloring the -> arrow, even if it's in a comment
					if !(e.mode == mode.HTML || e.mode == mode.XML || e.mode == mode.Markdown || e.mode == mode.ReStructured || e.mode == mode.Blank || e.mode == mode.Config || e.mode == mode.CSV || e.mode == mode.HCL || isShell(e.mode) || e.mode == mode.Docker || e.mode == mode.Ini || e.mode == mode.Just || e.mode == mode.TOML || e.mode == mode.YAML) && strings.Contains(line, "->") {
						arrowIndex = strings.Index(line, "->")
						arrowBeforeCommentMarker = true

						for _, marker = range commentMarkers {
							commentIndex = strings.Index(line, marker)
							if commentIndex != -1 && commentIndex < arrowIndex {
								if marker == "(*" && (e.mode == mode.OCaml || e.mode == mode.StandardML || e.mode == mode.Haskell) {
									arrowBeforeCommentMarker = false
									break
								}
								if marker == "{-" && (e.mode == mode.Elm || e.mode == mode.Haskell) {
									arrowBeforeCommentMarker = false
									break
								}
								if marker != "(*" && marker != "{-" {
									arrowBeforeCommentMarker = false
									break
								}
							}
						}

						if arrowBeforeCommentMarker {
							// arrow is before comment marker, color the arrow
							coloredString = unEscapeFunction(tout.DarkTags(e.ArrowReplace(string(textWithTags))))
						}
					}
				}

				// Extract a slice of runes and color attributes
				if len(coloredString) >= len(cc) {
					cc = make([]vt.CharAttribute, len(coloredString)*2)
				}
				n := tout.ExtractToSlice(coloredString, &cc)
				runesAndAttributes = cc[:n]

				// Also handle things like ZALGO HE COMES which contains unicode "mark" runes
				// TODO: Also handle all languages in v2/test/problematic.desktop
				for k, ra = range runesAndAttributes {
					if unicode.IsMark(ra.R) {
						// Replace the "unprintable" (for a terminal emulator) characters
						runesAndAttributes[k].R = controlRuneReplacement
					}
				}

				e.applyAccentHighlights(line, runesAndAttributes)
				if e.showTypoHighlights {
					e.applyTypoHighlights(line, singleLineCommentMarker, runesAndAttributes)
				}

				// If e.rainbowParenthesis is true and we're not in a comment or a string, enable rainbow parenthesis
				if e.mode != mode.Git && e.mode != mode.Email && e.rainbowParenthesis && q.None() && !q.hasSingleLineComment && !q.stoppedMultiLineComment {
					thisLineParCount, thisLineBraCount = q.ParBraCount(trimmedLine)
					parCountBeforeThisLine = q.parCount - thisLineParCount
					braCountBeforeThisLine = q.braCount - thisLineBraCount
					if e.rainbowParen(&parCountBeforeThisLine, &braCountBeforeThisLine, &runesAndAttributes, singleLineCommentMarker, ignoreSingleQuotes) == errUnmatchedParenthesis {
						// Don't mark the rest of the parenthesis as wrong, even though this one is
						q.parCount = 0
						q.braCount = 0
					}
				}

				e.pos.mut.Lock()
				skipX := e.pos.offsetX
				e.pos.mut.Unlock()

				matchForAnotherN = 0
				untilNextJumpLetter = 0
				letter = rune(0)
				tx, ty = uint(0), uint(0)

				for runeIndex, ra = range runesAndAttributes {
					if skipX > 0 {
						skipX--
						continue
					}
					// Check if this character falls within an active text selection
					// runeIndex is the display X (column in the tab-expanded line)
					inSelection := e.selection != nil && e.selection.ContainsPos(y+offsetY, runeIndex)
					if ra.R == ' ' {
						fg = e.Foreground
					} else {
						fg = ra.A

						if matchForAnotherN > 0 {
							// Coloring an already found match
							fg = e.SearchHighlight
							matchForAnotherN--
						} else if hasSearchTerm && (ra.R == searchTermRunes[0] || (searchCaseInsensitive && unicode.ToLower(ra.R) == unicode.ToLower(searchTermRunes[0]))) {
							// Potential search highlight match
							length = len(searchTermRunes)
							counter = 0
							match = true
							for i = runeIndex; i < (runeIndex + length); i++ {
								if i >= len(runesAndAttributes) {
									match = false
									break
								}
								ra2 = runesAndAttributes[i]
								searchRune := searchTermRunes[counter]
								if searchCaseInsensitive {
									if unicode.ToLower(ra2.R) != unicode.ToLower(searchRune) {
										match = false
										break
									}
								} else if ra2.R != searchRune {
									// mismatch, not a hit
									match = false
									break
								}
								counter++
							}
							if match {
								fg = e.SearchHighlight
								matchForAnotherN = length - 1
							}
						} else if e.jumpToLetterMode {
							letter = ra.R
							// Highlight some letters, and make it possible for the user to jump directly to these after pressing ctrl-l
							tx = cx + uint(lineRuneCount)           // the x position
							ty = cy + uint(y) + uint(e.pos.offsetY) // adding offset to get the position in the file and not only on the screen
							if untilNextJumpLetter <= 0 && !e.HasJumpLetter(letter) && e.RegisterJumpLetter(letter, ColIndex(tx), LineIndex(ty)) {
								untilNextJumpLetter = 60
								fg = e.JumpToLetterColor // foreground color for the highlighted "jump to letter"
							} else {
								untilNextJumpLetter--
								fg = e.CommentColor // foreground color for the non-highlighted letters
							}
						}
					}

					// Matching curly brace at the cursor position takes priority over other fg colors
					if hasCurlyMatch &&
						((LineIndex(y+offsetY) == cursorDataYForCurly && runeIndex == cursorDisplayXForCurly) ||
							(LineIndex(y+offsetY) == matchCurlyDataY && runeIndex == matchCurlyDisplayX)) {
						fg = matchingCurlyColor
					}

					if ra.R != '\t' {
						letter = ra.R
						rw = runewidth.RuneWidth(letter)
						if unicode.IsControl(letter) {
							letter = controlRuneReplacement
							rw = 1
						} else if useASCII && letter > 127 {
							letter = '?'
							rw = 1
						}
						tx = cx + lineRuneCount
						ty = cy + uint(y)
						if tx < cw {
							// Rainbow paren colors and matching curly brace colors take priority over the current-line highlight
							isRainbowParen := e.rainbowParenthesis && (letter == '(' || letter == ')' || letter == '[' || letter == ']')
							isMatchingCurly := hasCurlyMatch &&
								((LineIndex(y+offsetY) == cursorDataYForCurly && runeIndex == cursorDisplayXForCurly) ||
									(LineIndex(y+offsetY) == matchCurlyDataY && runeIndex == matchCurlyDisplayX))
							if rw == 2 && tx+1 < cw {
								// Wide character (CJK etc): use the wide-char canvas function
								if inSelection {
									c.WriteWideRuneBNoLock(tx, ty, e.NanoHelpForeground, e.NanoHelpBackground, letter)
								} else if highlightCurrentLine && (e.highlightCurrentText || e.highlightCurrentLine) && !isRainbowParen && !isMatchingCurly {
									c.WriteWideRuneBNoLock(tx, ty, e.HighlightForeground, e.Background, letter)
								} else {
									c.WriteWideRuneBNoLock(tx, ty, fg, bg, letter)
								}
							} else if rw <= 1 {
								if inSelection {
									c.WriteRuneBNoLock(tx, ty, e.NanoHelpForeground, e.NanoHelpBackground, letter)
								} else if highlightCurrentLine && (e.highlightCurrentText || e.highlightCurrentLine) && !isRainbowParen && !isMatchingCurly {
									c.WriteRuneBNoLock(tx, ty, e.HighlightForeground, e.Background, letter)
								} else {
									c.WriteRuneBNoLock(tx, ty, fg, bg, letter)
								}
							}
							lineRuneCount += uint(rw)
						}
					} else {
						tabBg := e.Background
						if inSelection {
							tabBg = e.NanoHelpBackground
						}
						// Clamp, or the tab spills into the line below
						if tx = cx + lineRuneCount; tx < cw {
							c.Write(tx, cy+uint(y), fg, tabBg, tabString[:min(uint(e.indentation.PerTab), cw-tx)])
						}
						lineRuneCount += uint(e.indentation.PerTab)
					}

				}
			}
		} else { // no syntax highlighting
			// Man pages are special
			if e.mode == mode.ManPage {
				line = handleManPageEscape(line)
			}
			if e.selection != nil {
				// Render character by character so that selection highlighting is visible
				skipX := e.pos.offsetX
				for runeIndex, r := range []rune(line) {
					if skipX > 0 {
						skipX--
						continue
					}
					rw := runewidth.RuneWidth(r)
					if useASCII && r > 127 {
						r = '?'
						rw = 1
					}
					if cx+lineRuneCount+uint(rw) > cw {
						break
					}
					inSel := e.selection.ContainsPos(y+offsetY, runeIndex)
					fgColor := e.Foreground
					bgColor := e.Background
					if inSel {
						fgColor = e.NanoHelpForeground
						bgColor = e.NanoHelpBackground
					}
					writeRuneOfWidth(c, cx+lineRuneCount, cy+uint(y), fgColor, bgColor.Background(), r, rw)
					lineRuneCount += uint(rw)
				}
			} else {
				// Output a regular line, scrolled to the current e.pos.offsetX
				screenLine = e.ChopLine(line, int(cw))
				screenLine = asciiFallback(screenLine)
				if screenLineWidth := uint(runewidth.StringWidth(screenLine)); screenLineWidth == uint(utf8.RuneCountInString(screenLine)) {
					// One cell per rune
					c.Write(cx+lineRuneCount, cy+uint(y), e.Foreground, e.Background, screenLine)
					lineRuneCount += screenLineWidth
				} else {
					for _, r := range screenLine {
						rw = runewidth.RuneWidth(r)
						if cx+lineRuneCount+uint(rw) > cw {
							break
						}
						writeRuneOfWidth(c, cx+lineRuneCount, cy+uint(y), e.Foreground, bg, r, rw)
						lineRuneCount += uint(rw)
					}
				}
			}
		}

		// Fill the rest of the line on the canvas with "blanks"
		// TODO: This may draw the wrong number of blanks, since lineRuneCount should really be the number of visible glyphs at this point. This is problematic for emojis.
		yp = cy + uint(y)
		xp = cx + lineRuneCount
		if int(cw-lineRuneCount) > 0 {
			if highlightCurrentLine && e.highlightCurrentLine {
				c.WriteRunesB(xp, yp, e.HighlightForeground, e.Background, ' ', cw-lineRuneCount)
			} else {
				c.WriteRunesB(xp, yp, e.Foreground, bg, ' ', cw-lineRuneCount)
			}
		}
		// Draw a left-pointing arrow after the current debug line
		if debugCurrentLine && xp+1 < cw {
			indicatorColor := e.ImageColor
			if useASCII {
				if xp+5 < cw {
					c.WriteRuneBNoLock(xp+1, yp, indicatorColor, bg, '<')
					c.WriteRuneBNoLock(xp+2, yp, indicatorColor, bg, '-')
					c.WriteRuneBNoLock(xp+3, yp, indicatorColor, bg, '-')
					c.WriteRuneBNoLock(xp+4, yp, indicatorColor, bg, '-')
				}
			} else {
				if xp+4 < cw {
					c.WriteRuneBNoLock(xp+1, yp, indicatorColor, bg, '◀')
					c.WriteRuneBNoLock(xp+2, yp, indicatorColor, bg, '─')
					c.WriteRuneBNoLock(xp+3, yp, indicatorColor, bg, '─')
				}
			}
		}

		// Draw a dotted line to remind the user of where the N-column limit is
		columnLimit := e.softWrapLimit
		if e.wrapWhenTyping && e.wrapLimitWhenTyping > 0 {
			columnLimit = e.wrapLimitWhenTyping
		}
		if (e.showColumnLimit || e.mode == mode.Git) && lineRuneCount <= uint(columnLimit) {
			c.WriteRune(uint(columnLimit), yp, dottedLineColor, bg, wrapMarkerRune)
		}

		// Draw virtual cursors for block editing mode by changing the background color
		if e.blockMode && e.blockCursors != nil {
			fileLineY := int(y + offsetY)
			if virtualCursorAbsX, exists := e.blockCursors[fileLineY]; exists {
				virtualCursorScreenX := virtualCursorAbsX - e.pos.offsetX
				if virtualCursorScreenX >= 0 && virtualCursorScreenX < int(cw) {
					c.WriteBackgroundNoLock(uint(virtualCursorScreenX), yp, e.MultiCursorBackground)
				}
			}
		}

	}
}

// ArrowReplace can syntax highlight pointer arrows in C and C++ and function arrows in other languages
func (e *Editor) ArrowReplace(s string) string {
	// TODO: Use the function that checks if e.mode is "C-like".
	// TODO: Don't hardcode colors here, introduce theme.CArrow, theme.Arrow and theme.ArrowField instead.
	arrowColor, fieldColor := e.arrowColorNames()
	s = strings.ReplaceAll(s, ">-<", "><off><"+arrowColor+">-<")
	return strings.ReplaceAll(s, ">"+Escape(">"), "><off><"+arrowColor+">"+Escape(">")+"<off><"+fieldColor+">")
}

func (e *Editor) arrowColorNames() (string, string) {
	if e.mode == mode.Arduino || e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp || e.mode == mode.ObjC || e.mode == mode.Shader {
		return e.cArrowColorNames()
	}
	return e.Star, syntax.DefaultTextConfig.Protected
}

func (e *Editor) cArrowColorNames() (string, string) {
	arrowColor := syntax.DefaultTextConfig.Class
	fieldColor := syntax.DefaultTextConfig.Protected
	if e.Name == "Zulu" {
		arrowColor = "yellow"
		fieldColor = "cyan" // lightcyan
	}
	return arrowColor, fieldColor
}

func (e *Editor) ternaryAccentMode() bool {
	switch e.mode {
	case mode.Arduino, mode.Brim, mode.C, mode.Cpp, mode.ObjC, mode.Shader,
		mode.C3, mode.CS, mode.Crystal, mode.D, mode.Dart, mode.Haxe,
		mode.Java, mode.JavaScript, mode.TypeScript, mode.PHP, mode.Perl,
		mode.Ruby, mode.Swift, mode.V:
		return true
	default:
		return false
	}
}

func colorNameToAttribute(colorName string) (vt.AttributeColor, bool) {
	if colorName == "" {
		return 0, false
	}
	if attr, ok := vt.DarkColorMap[colorName]; ok {
		return attr, true
	}
	if attr, ok := vt.DarkColorMap[strings.ToLower(colorName)]; ok {
		return attr, true
	}
	if attr, ok := vt.LightColorMap[colorName]; ok {
		return attr, true
	}
	if attr, ok := vt.LightColorMap[strings.ToLower(colorName)]; ok {
		return attr, true
	}
	return 0, false
}

func isIdentifierRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func (e *Editor) applyAccentHighlights(line string, runesAndAttributes []vt.CharAttribute) {
	arrowColor, _ := e.cArrowColorNames()
	arrowAttr, arrowOK := colorNameToAttribute(arrowColor)
	keywordAttr, keywordOK := colorNameToAttribute(e.Theme.Keyword)
	lineRunes := []rune(line)
	if len(lineRunes) == 0 || len(runesAndAttributes) == 0 {
		return
	}
	maxLen := min(len(runesAndAttributes), len(lineRunes))
	if e.ternaryAccentMode() {
		if keywordOK {
			for i := 1; i+1 < maxLen; i++ {
				if (lineRunes[i] == '?' || lineRunes[i] == ':') && lineRunes[i-1] == ' ' && lineRunes[i+1] == ' ' {
					runesAndAttributes[i].A = keywordAttr
				}
			}
		}
	}
	if arrowOK && (e.mode == mode.GDScript || e.mode == mode.Python) {
		for i := 0; i < maxLen; i++ {
			if lineRunes[i] != '@' {
				continue
			}
			if i > 0 && isIdentifierRune(lineRunes[i-1]) {
				continue
			}
			if i+1 >= maxLen || !isIdentifierRune(lineRunes[i+1]) {
				continue
			}
			end := i + 2
			for end < maxLen && isIdentifierRune(lineRunes[end]) {
				end++
			}
			for j := i; j < end; j++ {
				runesAndAttributes[j].A = arrowAttr
			}
			i = end - 1
		}
	}
}

// replaceColorTagsInURL handles a special case where the highlight package doesn't handle URL's with "//" too well.
// This function is a bit of a hack, until this editor uses a different syntax highlighting package.
func (e *Editor) replaceColorTagsInURL(input string) string {
	var (
		fields    = strings.Split(input, " ")
		newFields = make([]string, len(fields))
	)
	for i, field := range fields {
		if strings.Contains(field, ">:<off>") && strings.Contains(field, ">//") {
			newFields[i] = colorTagRegex.ReplaceAllString(field, "<"+e.Theme.String+">") + "<" + e.Theme.Plaintext + ">"
		} else {
			newFields[i] = field
		}
	}
	return strings.Join(newFields, " ")
}

// ChopLine takes a string where the tabs have been expanded
// and scrolls it + chops it up for display in the current viewport.
// e.pos.offsetX and the given viewportWidth are respected.
func (e *Editor) ChopLine(line string, viewportWidth int) string {
	var (
		resultRunes []rune
		width       int
		offset      int
		w           int
	)
	// Skip runes until the horizontal offset has been reached
	for i, r := range line {
		w = runewidth.RuneWidth(r)
		if width+w > e.pos.offsetX {
			offset = i
			break
		}
		width += w
	}
	// Collect runes until the viewport width has been reached
	width = 0
	for _, r := range line[offset:] {
		w = runewidth.RuneWidth(r)
		if width+w > viewportWidth {
			break
		}
		resultRunes = append(resultRunes, r)
		width += w
	}
	return string(resultRunes)
}

// LastDataPosition returns the last X index for this line, for the data (does not expand tabs)
// Can be negative, if the line is empty.
func (e *Editor) LastDataPosition(n LineIndex) int {
	return utf8.RuneCountInString(e.Line(n)) - 1
}
