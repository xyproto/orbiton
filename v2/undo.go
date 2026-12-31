package main

import (
	"errors"
	"slices"
	"sync"
	"unsafe"
)

// Undo is a struct that can store several states of the editor and position
type Undo struct {
	mut                  *sync.RWMutex
	redoBuffer           *Undo // if set, cleared when a new snapshot is taken (i.e. a new edit is made)
	editorCopies         []Editor
	lineChanges          []lineChange
	newestLines          [][]rune
	editorPositionCopies []Position
	index                int
	count                int
	maxSize              int
	maxMemoryUse         uint64 // can be <= 0 to not check for memory use
	ignoreSnapshots      bool   // used when playing back macros
	ignoreRedoClear      bool   // used when snapshotting as part of a redo operation
}

type lineChange struct {
	before, after int
	lines         [][]rune
}

func sameLine(a, b []rune) bool {
	return (a == nil) == (b == nil) && slices.Equal(a, b)
}

func copyLine(line []rune) []rune {
	if line == nil {
		return nil
	}
	return append(make([]rune, 0, len(line)), line...)
}

func snapshotLines(newest [][]rune, lines map[int][]rune) ([][]rune, lineChange) {
	n := 0
	for y := range lines {
		n = max(n, y+1)
	}
	line := func(y int) []rune {
		runes, ok := lines[y]
		if ok && runes == nil {
			return []rune{}
		}
		return runes
	}
	shortest := min(n, len(newest))
	before := 0
	for before < shortest && sameLine(newest[before], line(before)) {
		before++
	}
	after := 0
	for after < shortest-before && sameLine(newest[len(newest)-1-after], line(n-1-after)) {
		after++
	}
	current := make([][]rune, n)
	copy(current, newest[:before])
	copy(current[n-after:], newest[len(newest)-after:])
	for y := before; y < n-after; y++ {
		if y < len(newest) && sameLine(newest[y], line(y)) {
			current[y] = newest[y]
		} else {
			current[y] = copyLine(line(y))
		}
	}
	return current, lineChange{before, after, slices.Clone(newest[before : len(newest)-after])}
}

func (c lineChange) undo(newer [][]rune) [][]rune {
	return slices.Concat(newer[:c.before], c.lines, newer[len(newer)-c.after:])
}

const (
	initialUndoSize     = 8
	defaultMaxUndoCount = 512
	undoGrowthFactor    = 2
	defaultUndoMemory   = 0 // 32 * 1024 * 1024
)

var (
	// Redo buffer, populated on undo, cleared on new edits
	redo = NewUndo(defaultMaxUndoCount, defaultUndoMemory)

	// Circular undo buffer that starts small and grows as needed
	undo = NewUndo(defaultMaxUndoCount, defaultUndoMemory).WithRedoBuffer(redo)

	// Save the contents of one switch.
	// Used when switching between a .c or .cpp file to the corresponding .h file.
	switchBuffer = NewUndo(1, defaultUndoMemory)

	// Save a copy of the undo stack when switching between files
	switchUndoBackup = NewUndo(defaultMaxUndoCount, defaultUndoMemory)
)

// NewUndo takes arguments that are only for initializing the undo buffers
func NewUndo(maxSize int, maxMemoryUse uint64) *Undo {
	// Start with a small initial size or the max size if it's very small
	initialSize := min(maxSize, initialUndoSize)

	return &Undo{
		mut:                  &sync.RWMutex{},
		editorCopies:         make([]Editor, initialSize),
		lineChanges:          make([]lineChange, initialSize),
		editorPositionCopies: make([]Position, initialSize),
		index:                0,
		count:                0,
		maxSize:              maxSize,
		maxMemoryUse:         maxMemoryUse,
		ignoreSnapshots:      false,
	}
}

// IgnoreSnapshots is used when playing back macros, to snapshot the macro playback as a whole instead
func (u *Undo) IgnoreSnapshots(b bool) {
	u.ignoreSnapshots = b
}

// WithRedoBuffer links a redo buffer that will be cleared whenever a new snapshot is taken
func (u *Undo) WithRedoBuffer(r *Undo) *Undo {
	u.redoBuffer = r
	return u
}

// IgnoreRedoClear is used when snapshotting as part of a redo, to keep the redo buffer intact
func (u *Undo) IgnoreRedoClear(b bool) {
	u.ignoreRedoClear = b
}

// Reset clears all stored states
func (u *Undo) Reset() {
	u.mut.Lock()
	defer u.mut.Unlock()
	u.index = 0
	u.count = 0
	u.newestLines = nil
	clear(u.lineChanges)
}

func lineMemoryFootprint(lines [][]rune) uint64 {
	sum := uint64(cap(lines)) * uint64(unsafe.Sizeof([]rune{}))
	for _, line := range lines {
		sum += uint64(cap(line)) * uint64(unsafe.Sizeof(rune(0)))
	}
	return sum
}

// MemoryFootprint returns how much memory one Undo struct is using
func (u *Undo) MemoryFootprint() uint64 {
	sum := lineMemoryFootprint(u.newestLines)
	for _, change := range u.lineChanges {
		sum += lineMemoryFootprint(change.lines)
	}
	sum += uint64(unsafe.Sizeof(u.index))
	sum += uint64(unsafe.Sizeof(u.count))
	sum += uint64(unsafe.Sizeof(u.maxSize))
	sum += uint64(unsafe.Sizeof(u.editorCopies))
	sum += uint64(unsafe.Sizeof(u.editorPositionCopies))
	sum += uint64(unsafe.Sizeof(u.mut))
	sum += uint64(unsafe.Sizeof(u.maxMemoryUse))
	// Add the actual capacity of the slices
	sum += uint64(cap(u.editorCopies)) * uint64(unsafe.Sizeof(Editor{}))
	sum += uint64(cap(u.lineChanges)) * uint64(unsafe.Sizeof(lineChange{}))
	sum += uint64(cap(u.editorPositionCopies)) * uint64(unsafe.Sizeof(Position{}))
	return sum
}

// grow expands the circular buffer when more space is needed
func (u *Undo) grow() {
	currentSize := len(u.editorCopies)
	newSize := min(currentSize*undoGrowthFactor, u.maxSize)

	// If we can't grow anymore, we're at max capacity
	if newSize <= currentSize {
		return
	}

	// Create new slices with larger capacity
	newEditorCopies := make([]Editor, newSize)
	newLineChanges := make([]lineChange, newSize)
	newEditorPositionCopies := make([]Position, newSize)

	// Copy existing data to new slices
	// Handle the circular nature of the buffer
	if u.count > 0 {
		// Find the oldest entry in the circular buffer
		oldestIndex := u.index - u.count
		if oldestIndex < 0 {
			oldestIndex += currentSize
		}

		const withLines = true

		copied := 0
		for i := 0; i < u.count; i++ {
			srcIndex := (oldestIndex + i) % currentSize
			newEditorCopies[copied] = *(u.editorCopies[srcIndex].Copy(withLines))
			newLineChanges[copied] = u.lineChanges[srcIndex]
			newEditorPositionCopies[copied] = u.editorPositionCopies[srcIndex]
			copied++
		}

		// Reset index to point to the next free slot
		u.index = u.count
	}

	// Replace the slices
	u.editorCopies = newEditorCopies
	u.lineChanges = newLineChanges
	u.editorPositionCopies = newEditorPositionCopies
}

// Snapshot will store a snapshot, and move to the next position in the circular buffer
func (u *Undo) Snapshot(e *Editor) {
	if u.ignoreSnapshots {
		return
	}

	// New edits clear the redo buffer, unless this snapshot is part of a redo operation
	if !u.ignoreRedoClear && u.redoBuffer != nil {
		u.redoBuffer.Reset()
	}

	u.mut.Lock()
	defer u.mut.Unlock()

	// Check if we need to grow the buffer
	if u.count >= len(u.editorCopies) && len(u.editorCopies) < u.maxSize {
		u.grow()
	}

	const withLines = false

	u.editorCopies[u.index] = *(e.Copy(withLines))
	lines, change := snapshotLines(u.newestLines, e.lines)
	if u.count > 0 {
		u.lineChanges[(u.index+len(u.lineChanges)-1)%len(u.lineChanges)] = change
	}
	u.newestLines = lines
	u.lineChanges[u.index] = lineChange{}
	u.editorPositionCopies[u.index] = e.pos

	// Go forward 1 step in the circular buffer
	u.index++

	// Circular buffer wrap
	if u.index >= len(u.editorCopies) {
		u.index = 0
	}

	// Update count (don't exceed buffer size)
	if u.count < len(u.editorCopies) {
		u.count++
	}

	// If the undo buffer uses too much memory, reduce the size
	if u.maxMemoryUse > 0 && u.MemoryFootprint() > u.maxMemoryUse {
		u.shrinkForMemory()
	}
}

// shrinkForMemory reduces the buffer size when memory usage is too high
func (u *Undo) shrinkForMemory() {
	newSize := max(len(u.editorCopies)/2, initialUndoSize)

	// Keep only the most recent entries
	keepCount := min(u.count, newSize)

	newEditorCopies := make([]Editor, newSize)
	newLineChanges := make([]lineChange, newSize)
	newEditorPositionCopies := make([]Position, newSize)

	const withLines = true

	// Copy the most recent entries
	for i := range keepCount {
		srcIndex := u.index - keepCount + i
		if srcIndex < 0 {
			srcIndex += len(u.editorCopies)
		}

		newEditorCopies[i] = *(u.editorCopies[srcIndex].Copy(withLines))
		newLineChanges[i] = u.lineChanges[srcIndex]
		newEditorPositionCopies[i] = u.editorPositionCopies[srcIndex]
	}

	// Update the undo struct
	u.editorCopies = newEditorCopies
	u.lineChanges = newLineChanges
	u.editorPositionCopies = newEditorPositionCopies
	u.index = keepCount % newSize
	u.count = keepCount
}

// Restore will restore a previous snapshot, and move to the previous position in the circular buffer
func (u *Undo) Restore(e *Editor) error {
	u.mut.Lock()
	defer u.mut.Unlock()

	if u.count == 0 {
		return errors.New("no undo state available")
	}

	// Go back 1 step in the circular buffer
	u.index--
	if u.index < 0 {
		u.index = len(u.editorCopies) - 1
	}

	// Decrease count since we're moving backwards
	u.count--

	lines := make(map[int][]rune, len(u.newestLines))
	for y, line := range u.newestLines {
		if line != nil {
			lines[y] = copyLine(line)
		}
	}
	if u.count > 0 {
		previous := (u.index + len(u.lineChanges) - 1) % len(u.lineChanges)
		u.newestLines = u.lineChanges[previous].undo(u.newestLines)
		u.lineChanges[previous] = lineChange{}
	} else {
		u.newestLines = nil
	}

	// Restore the state from this index
	e.RestoreFrom(&u.editorCopies[u.index], lines, u.editorPositionCopies[u.index])
	return nil
}

// Len will return the current number of stored undo snapshots
func (u *Undo) Len() int {
	u.mut.RLock()
	defer u.mut.RUnlock()
	return u.count
}

// PeekFilename returns the filename of the most recently stored editor snapshot,
// or an empty string if the buffer is empty.
func (u *Undo) PeekFilename() string {
	u.mut.RLock()
	defer u.mut.RUnlock()
	if u.count == 0 {
		return ""
	}
	peekIndex := u.index - 1
	if peekIndex < 0 {
		peekIndex = len(u.editorCopies) - 1
	}
	return u.editorCopies[peekIndex].filename
}
