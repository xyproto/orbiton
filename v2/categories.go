package main

import (
	"path/filepath"

	"github.com/xyproto/mode"
)

// cLikeFunction checks if the given mode is a language with C-like function definitions
func cLikeFunction(m mode.Mode) bool {
	return m == mode.Arduino || m == mode.Brim || m == mode.C || m == mode.CS || m == mode.Cpp || m == mode.D || m == mode.Dart || m == mode.Hare || m == mode.Jakt || m == mode.JavaScript || m == mode.ObjC || m == mode.Scala || m == mode.Shader || m == mode.TypeScript || m == mode.Zig
}

// cLikeFor checks if the given mode is a language with C-like for expressions
func cLikeFor(m mode.Mode) bool {
	return m == mode.Arduino || m == mode.Beef || m == mode.Brim || m == mode.C || m == mode.Cpp || m == mode.ObjC || m == mode.Shader || m == mode.Zig || m == mode.Java || m == mode.JavaScript || m == mode.Kotlin || m == mode.TypeScript || m == mode.D || m == mode.Dart || m == mode.Hare || m == mode.Jakt || m == mode.Scala
}

// cLikeSwitch checks if the given mode is a language with C-like switch/case expressions
func cLikeSwitch(m mode.Mode) bool {
	return m == mode.Arduino || m == mode.Beef || m == mode.Brim || m == mode.C || m == mode.Cpp || m == mode.ObjC || m == mode.Shader || m == mode.Go || m == mode.Java || m == mode.JavaScript || m == mode.Kotlin || m == mode.TypeScript || m == mode.D || m == mode.Dart || m == mode.Hare || m == mode.Jakt || m == mode.Scala
}

// ProgrammingLanguage returns true if the current mode appears to be a programming language and not a document, configuration format or similar
func ProgrammingLanguage(m mode.Mode) bool {
	// TODO: Update this, and the NoSmartIndentation. Make sure all languages are covered.
	switch m {
	// A list of "not programming" languages
	case mode.AIDL, mode.ASCIIDoc, mode.Amber, mode.Bazel, mode.Blank, mode.Config, mode.CSV, mode.Dhall, mode.Email, mode.FSTAB, mode.Git, mode.GoAssembly, mode.HCL, mode.HIDL, mode.HTML, mode.Ini, mode.JSON, mode.Log, mode.M4, mode.ManPage, mode.Markdown, mode.Nmap, mode.Nroff, mode.Pkl, mode.PolicyLanguage, mode.Protobuf, mode.ReStructured, mode.SCDoc, mode.SQL, mode.Text, mode.TOML, mode.VersionChecker, mode.WGSL, mode.XML, mode.YAML:
		return false
	}
	return true
}

// GenericCode returns true if the file has an unrecognized extension, so that it may be
// source code in an unknown programming language. Extension-less files and text files are not included.
func (e *Editor) GenericCode() bool {
	return e.mode == mode.Blank && !e.binaryFile && filepath.Ext(e.filename) != ""
}

// ProgrammingLanguage returns true if the current mode appears to be a programming language,
// or if the file may be source code in an unknown programming language
func (e *Editor) ProgrammingLanguage() bool {
	return ProgrammingLanguage(e.mode) || e.GenericCode()
}

// proseMode returns true for prose, as opposed to code, scripts or configuration
func proseMode(m mode.Mode) bool {
	switch m {
	case mode.ASCIIDoc, mode.Email, mode.Git, mode.Markdown, mode.Nroff, mode.ReStructured, mode.SCDoc, mode.Text:
		return true
	}
	return false
}

// hasMarkdownHeadings returns true if the mode uses "#" as a heading marker
// (like Markdown), as opposed to a comment character (like most config formats).
func hasMarkdownHeadings(m mode.Mode) bool {
	switch m {
	case mode.ASCIIDoc, mode.ManPage, mode.Markdown, mode.Nroff, mode.ReStructured, mode.SCDoc, mode.Text:
		return true
	}
	return false
}

// NoSmartIndentation returns true if the current mode should probably not have smart tab indentation
func (e *Editor) NoSmartIndentation() bool {
	if e.GenericCode() {
		return false
	}
	switch e.mode {
	case mode.Assembly, mode.Blank, mode.CSV, mode.Email, mode.GoAssembly, mode.Ini, mode.Log, mode.ManPage, mode.Markdown, mode.Nroff, mode.OCaml, mode.Perl, mode.ReStructured, mode.SQL, mode.Spec, mode.StandardML, mode.Text:
		return true
	}
	return false
}

// UsingGDBMightWork evaluates if using GDB might work, for this file type
func (e *Editor) UsingGDBMightWork() bool {
	switch e.mode {
	case mode.AIDL, mode.ASCIIDoc, mode.Amber, mode.Arduino, mode.Basic, mode.Bat, mode.Bazel, mode.Blank, mode.CMake, mode.CS, mode.Clojure, mode.Config, mode.CSV, mode.Dart, mode.Dhall, mode.Email, mode.Erlang, mode.FSTAB, mode.Git, mode.Gradle, mode.HCL, mode.HIDL, mode.HTML, mode.Ini, mode.JSON, mode.Java, mode.JavaScript, mode.Just, mode.Kotlin, mode.Lisp, mode.Log, mode.Lua, mode.M4, mode.Make, mode.ManPage, mode.Markdown, mode.Nix, mode.Nroff, mode.Oak, mode.Perl, mode.Pkl, mode.PolicyLanguage, mode.Protobuf, mode.Python, mode.SCDoc, mode.Starlark, mode.SQL, mode.Scala, mode.Shell, mode.Fish, mode.Oil, mode.Teal, mode.Text, mode.TOML, mode.TypeScript, mode.WGSL, mode.VersionChecker, mode.Vim, mode.XML, mode.YAML:
		// Most likely "no"
		return false
	case mode.Zig:
		// Could maybe have worked, but it didn't
		return false
	case mode.Ada, mode.Agda, mode.Algol68, mode.Assembly, mode.Battlestar, mode.Brim, mode.Cpp, mode.Crystal, mode.D, mode.Go, mode.GoAssembly, mode.Haskell, mode.Nim, mode.Mojo, mode.ObjC, mode.OCaml, mode.ObjectPascal, mode.Odin, mode.StandardML, mode.V:
		// Maybe, but needs testing!
		return true
	case mode.C, mode.Rust:
		// Yes, tested
		return true
	}
	// Unrecognized, assume that gdb might work with it?
	return true
}

// CanRun checks if the current file mode supports running executables after building
func (e *Editor) CanRun() bool {
	// Binary files: handled by Run() via the OS default application.
	if e.binaryFile {
		return true
	}
	switch e.mode {
	case mode.AIDL, mode.ASCIIDoc, mode.Amber, mode.Bazel, mode.Blank, mode.Config, mode.CSV, mode.Dhall, mode.Email, mode.FSTAB, mode.Git, mode.HCL, mode.HIDL, mode.HTML, mode.JSON, mode.Log, mode.M4, mode.ManPage, mode.Markdown, mode.Nroff, mode.Pkl, mode.PolicyLanguage, mode.Protobuf, mode.ReStructured, mode.SCDoc, mode.SQL, mode.Shader, mode.Text, mode.TOML, mode.VersionChecker, mode.WGSL, mode.XML, mode.YAML:
		return false
	case mode.Shell, mode.Fish, mode.Oil: // don't run, because it's not a good idea
		return false
	case mode.Zig: // TODO: Find out why running Zig programs is problematic, terminal emulator wise
		return false
	}
	return true
}
