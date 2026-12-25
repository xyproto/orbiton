package main

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyproto/vt"
)

func TestBookStatusMessageAboveBar(t *testing.T) {
	const cols, rows, cellW, cellH = 80, 24, 8, 16
	defer bookSetTemporaryStatusMsg("")

	e := NewSimpleEditor(cols)
	e.InsertStringAndMove(nil, "# Title")
	e.stickyStatusBars = true

	e.setBookState(BookModeText)
	c := vt.NewCanvasWithSize(cols, rows)
	sb := e.NewStatusBar(0, "")
	row := func(y uint) string {
		var b strings.Builder
		for x := range uint(cols) {
			r, _ := c.At(x, y)
			b.WriteRune(r)
		}
		return b.String()
	}
	sb.SetMessage("Saved it")
	sb.Draw(c, 0)
	if !strings.Contains(row(rows-2), "Saved it") {
		t.Errorf("text mode: no message above the bar: %q", row(rows-2))
	}
	if !strings.Contains(row(rows-1), "line 1 of") {
		t.Errorf("text mode: the bar does not show the line: %q", row(rows-1))
	}
	sb.markShown()
	sb.ClearAll(c, false)
	sb.Clear(c, false)
	if sb.Message() != "Saved it" {
		t.Error("the message was cleared right after it was shown")
	}
	sb.shownAt = time.Now().Add(-bookMinStatusDuration)
	sb.Clear(c, false)
	if sb.Message() != "" {
		t.Error("the message was not cleared after the minimum duration")
	}
	e.bookTextModeRender(c)
	sb.Draw(c, 0)
	if strings.Contains(row(rows-2), "Saved it") {
		t.Error("text mode: the message was not cleared")
	}

	e.setBookState(BookModeGraphical)
	editRows := int(e.bookEditRows(rows))
	strip := func(y int) []byte {
		img := e.bookComposeFullPage(cols*cellW, rows, editRows, cellH)
		sub := img.SubImage(image.Rect(0, y*cellH, cols*cellW, (y+1)*cellH)).(*image.RGBA)
		return slices.Clone(sub.Pix[:min(len(sub.Pix), cellH*img.Stride)])
	}
	barBefore, aboveBefore := strip(rows-1), strip(rows-2)
	bookSetTemporaryStatusMsg("Saved it")
	if int(e.bookEditRows(rows)) != editRows {
		t.Error("graphical mode: the message changes the page height")
	}
	if !slices.Equal(barBefore, strip(rows-1)) {
		t.Error("graphical mode: the message changes the bar")
	}
	if slices.Equal(aboveBefore, strip(rows-2)) {
		t.Error("graphical mode: no message above the bar")
	}
	bookSetTemporaryStatusMsg("")
	if !slices.Equal(aboveBefore, strip(rows-2)) {
		t.Error("graphical mode: the message was not cleared")
	}
}
