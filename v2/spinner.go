package main

import (
	"fmt"
	"time"

	"github.com/mattn/go-runewidth"
	"github.com/xyproto/vt"
)

type spinnerPosition int

const (
	spinnerUpperLeft spinnerPosition = iota
	spinnerBottomLine
	spinnerAfterText
)

const spinnerAnimationWidth = 9

var pacmanNoColor = []string{
	"| > · · |",
	"|  >· · |",
	"|   > · |",
	"|    >· |",
	"|     > |",
	"|      -|",
	"| · · < |",
	"| · ·<  |",
	"| · <   |",
	"| ·<    |",
	"| <     |",
	"|-· · · |",
}

var pacmanColor = []string{
	"<red>| <yellow>C<blue> · ·</blue> <red>|<off>",
	"<red>| <blue> <yellow>⊂<blue>· · <red>|<off>",
	"<red>| <blue>  <yellow>⊂<blue> · <red>|<off>",
	"<red>| <blue>   <yellow>⊂<blue>· <red>|<off>",
	"<red>| <blue>    <yellow>⊂ <red>|<off>",
	"<red>| <blue>     <yellow>○<red>|<off>",
	"<red>| <blue>· · <yellow>Ɔ <red>|<off>",
	"<red>| <blue>· ·<yellow>⊃<blue>  <red>|<off>",
	"<red>| <blue>· <yellow>⊃ <blue>  <red>|<off>",
	"<red>| <blue>·<yellow>⊃<blue>    <red>|<off>",
	"<red>| <yellow>⊃ <blue>    <red>|<off>",
	"<red>|<yellow>○<blue>· · · <red>|<off>",
}

var spinnerASCII = []string{
	"-",
	"\\",
	"|",
	"/",
}

func (e *Editor) bottomFreeRow(c *vt.Canvas) uint {
	bars := uint(0)
	if e.nanoMode.Load() {
		bars = 3
	} else if e.stickyStatusBars {
		bars = 1
	}
	h := c.H()
	if h <= bars {
		return 0
	}
	y := h - bars - 1
	for y > 0 && statusMessageOnRow(c, y) {
		y--
	}
	return y
}

// Spinner waits a bit, then displays a spinner together with the given message string (msg).
// Returns a quit channel (chan bool).
// The spinner is shown asynchronously.
// "true" must be sent to the quit channel once whatever operating that the spinner is spinning for is completed.
func (e *Editor) Spinner(c *vt.Canvas, _ *vt.TTY, umsg, _ string, startIn time.Duration, textColor vt.AttributeColor, position spinnerPosition) chan bool {
	quitChan := make(chan bool)
	go func() {
		// Divide the startIn time into 5, then wait while listening to the quitChan
		// If the quitChan does not receive anything by then, show the spinner
		const N = 50
		for range N {
			// Check if we should quit or wait
			select {
			case <-quitChan:
				return
			default:
				// Wait a tiny bit
				time.Sleep(startIn / N)
			}
		}

		// If c is nil, use the silent spinner
		if c == nil {
			// Wait for a true on the quit channel, then return
			<-quitChan
			return
		}

		bg := e.Background.String()

		var x, y uint
		if position == spinnerAfterText {
			x, y = e.GetXYAfterText()
			// Store the position after the message
			//x += ulen(msg) + 1
			// Move the cursor there
			//vt.SetXY(x, y)
		} else {
			// Find a good start location
			x = uint(int(c.Width()) / 7)
			y = uint(int(c.Height()) / 7)
			if position == spinnerBottomLine {
				y = e.bottomFreeRow(c)
				room := max(int(c.Width())-int(x)-spinnerAnimationWidth-1, 0)
				umsg = runewidth.Truncate(umsg, room, "")
			}
			// Move the cursor there
			vt.SetXY(x, y)
			// Store the position after the message
			x += uint(runewidth.StringWidth(umsg))
		}

		// Get the terminal codes for coloring the given user message
		msg := textColor.Get(umsg)
		if useASCII {
			msg = umsg
		}

		// Write a message
		fmt.Print(bg + msg)

		// Prepare to output colored text
		var (
			to               = vt.New()
			counter          uint
			spinnerAnimation []string
		)

		// Hide the cursor
		vt.ShowCursor(false)
		defer vt.ShowCursor(true)

		// Echo off
		vt.EchoOff()

		if useASCII {
			spinnerAnimation = spinnerASCII
		} else if envNoColor {
			spinnerAnimation = pacmanNoColor
		} else {
			spinnerAnimation = pacmanColor
		}

		// Start the spinner
		for {
			select {
			case <-quitChan:
				return
			default:
				vt.SetXY(x, y)
				// Iterate over the spinner frames as the counter increases
				to.Print(bg + spinnerAnimation[counter%ulen(spinnerAnimation)])
				counter++
				time.Sleep(32 * time.Millisecond) // for a smoother animation
			}
		}
	}()
	return quitChan
}
