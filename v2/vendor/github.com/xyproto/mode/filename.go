package mode

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// hasS checks if the given string slice contains the given string
func hasS(sl []string, s string) bool {
	return slices.Contains(sl, s)
}

// Detect looks at the filename and tries to guess what could be an appropriate editor mode.
func Detect(filename string) Mode {
	// A list of the most common configuration filenames that does not have an extension
	var (
		configFilenames = []string{"config", "environment", "group", "gshadow", "hostname", "hosts", "issue", "mirrorlist", "passwd", "shadow"}
		mode            Mode
	)

	baseFilename := filepath.Base(filename)
	ext := filepath.Ext(baseFilename)

	// Check if we should be in a particular mode for a particular type of file
	// TODO: Create a hash map to look up many of the extensions
	switch {
	case strings.HasSuffix(baseFilename, "_EDITMSG") ||
		baseFilename == "MERGE_MSG" ||
		baseFilename == "SQUASH_MSG" ||
		baseFilename == "EDIT_DESCRIPTION" ||
		(strings.HasPrefix(baseFilename, "git-") &&
			!strings.Contains(baseFilename, ".") &&
			strings.Count(baseFilename, "-") >= 2):
		// Git mode
		mode = Git
	case isDockerfile(baseFilename):
		mode = Docker
	case baseFilename == "Modelfile" || baseFilename == "modelfile":
		mode = Ollama
	case baseFilename == "svn-commit.tmp":
		mode = Subversion
	case baseFilename == "fstab":
		mode = FSTAB
	case baseFilename == "SKILL.md":
		mode = Skill
	case baseFilename == ".nvchecker.toml":
		mode = VersionChecker
	case ext == ".vimrc" || ext == ".vim" || ext == ".nvim":
		mode = Vim
	case ext == ".mk" || ext == ".mak" || ext == ".Mak" || isMakefile(baseFilename):
		// NOTE: This one MUST come before the ext == "" check below!
		mode = Make
	case ext == ".just" || ext == ".justfile" || baseFilename == "justfile":
		// NOTE: This one MUST come before the ext == "" check below!
		mode = Just
	case ext == ".bzl" || ext == ".bazel" || baseFilename == "BUILD" || baseFilename == "WORKSPACE":
		mode = Bazel
	case ext == ".yml" || ext == ".yaml":
		mode = YAML
	case ext == ".toml":
		mode = TOML
	case baseFilename == "Gemfile" || baseFilename == "Rakefile" || baseFilename == "Vagrantfile" || baseFilename == "Podfile":
		// NOTE: This one MUST come before the ext == "" check below!
		mode = Ruby
	case baseFilename == "go.work":
		mode = GoMod
	case ext == ".tf" || ext == ".tfvars" || ext == ".hcl":
		mode = HCL
	case ext == ".dhall":
		mode = Dhall
	case ext == ".pkl":
		mode = Pkl
	case strings.HasSuffix(filename, ".git/config") || ext == ".cfg" || ext == ".conf" || ext == ".service" || ext == ".target" || ext == ".socket" || ext == ".godot" || ext == ".import" || ext == ".tres" || ext == ".rc" || ext == ".prop" || ext == ".properties" || ext == ".env":
		fallthrough
	case ext == ".bp" || ext == ".rule" || (ext == "" && (strings.HasSuffix(baseFilename, "file") || strings.HasSuffix(baseFilename, "rc") || hasS(configFilenames, baseFilename))):
		mode = Config
	case ext == ".fish":
		mode = Fish
	case ext == ".oil" || ext == ".ysh" || baseFilename == "TINYBUILD":
		mode = Oil
	case ext == ".sh" || ext == ".install" || ext == ".ksh" || ext == ".tcsh" || ext == ".bash" || ext == ".zsh" || ext == ".local" || ext == ".profile" || baseFilename == "PKGBUILD" || baseFilename == "APKBUILD" || (strings.HasPrefix(baseFilename, ".") && strings.Contains(baseFilename, "sh")): // This last part covers .bashrc, .zshrc etc
		mode = Shell
	case baseFilename == ".gitignore" || baseFilename == ".ignore":
		mode = Ignore
	case baseFilename == "CMakeLists.txt" || ext == ".cmake":
		mode = CMake
	case strings.HasPrefix(baseFilename, "man.") && len(ext) > 4: // ie.: /tmp/man.0asdfadf
		mode = ManPage
	case strings.HasPrefix(baseFilename, "mutt-"): // ie.: /tmp/mutt-hostname-0000-0000-00000000000000000
		mode = Email
	case strings.HasSuffix(baseFilename, "Log.txt"): // ie. MinecraftLog.txt
		mode = Log
	default:
		switch ext {
		case ".1", ".2", ".3", ".4", ".5", ".6", ".7", ".8": // not .9
			mode = Nroff
		case ".a68":
			mode = Algol68
		case ".adb", ".gpr", ".ads", ".ada":
			mode = Ada
		case ".adoc":
			mode = ASCIIDoc
		case ".scdoc", ".scd":
			mode = SCDoc
		case ".abc":
			mode = ABC
		case ".abw", ".zabw":
			mode = Abiword
		case ".aidl":
			mode = AIDL
		case ".agda":
			mode = Agda
		case ".amber":
			mode = Amber
		case ".b":
			mode = Brim
		case ".bas", ".module", ".frm", ".cls", ".ctl", ".vbp", ".vbg", ".form", ".gambas":
			mode = Basic
		case ".bat":
			mode = Bat
		case ".bf":
			mode = Beef
		case ".blp":
			mode = Blueprint
		case ".bts":
			mode = Battlestar
		case ".c":
			mode = C
		case ".c3", ".c3c":
			mode = C3
		case ".cb", ".cbl", ".cob", ".cby", ".cobol":
			mode = COBOL
		case ".cm":
			// Standard ML project file
			mode = StandardML
		case ".cpp", ".cc", ".c++", ".cxx", ".hh", ".hpp", ".h", ".h++", ".C", ".H": // C++ mode
			// TODO: Find a way to discover is a .h file is most likely to be C or C++
			mode = Cpp
		case ".clj", ".clojure", ".cljs":
			mode = Clojure
		case ".cs": // C#
			mode = CS
		case ".csd", ".orc", ".sco":
			mode = CSound
		case ".css":
			mode = CSS
		case ".csv":
			mode = CSV
		case ".tsv":
			mode = CSV
		case ".csproj": // C# projects
			mode = XML
		case ".ck":
			mode = Chuck
		case ".cl", ".el", ".elisp", ".emacs", ".l", ".lisp", ".lsp":
			mode = Lisp
		case ".cr":
			mode = Crystal
		case ".d":
			mode = D
		case ".dart":
			mode = Dart
		case ".docx":
			mode = DOCX
		case ".dingo":
			mode = Dingo
		case ".patch", ".diff":
			mode = Diff
		case ".ex", ".exs":
			mode = Elixir
		case ".elm":
			mode = Elm
		case ".eml":
			mode = Email
		case ".erl", ".hrl":
			mode = Erlang
		case ".dsp":
			mode = Faust
		case ".f":
			mode = Fortran77
		case ".f90":
			mode = Fortran90
		case ".fnl":
			mode = Fennel
		case ".fs":
			mode = FSharp
		case ".gd":
			mode = GDScript
		case ".gt":
			mode = Garnet
		case ".go":
			mode = Go
		case ".gleam":
			mode = Gleam
		case ".glsl", ".hlsl", ".frag", ".vert", ".comp", ".geom", ".tesc", ".tese":
			mode = Shader
		case ".gradle":
			mode = Gradle
		case ".ha":
			mode = Hare
		case ".hal":
			mode = HIDL
		case ".hs", ".hts", ".cabal":
			mode = Haskell
		case ".htm", ".html":
			mode = HTML
		case ".http":
			mode = HTTP
		case ".hx", ".hxml":
			mode = Haxe
		case ".ini", ".editorconfig", ".desktop":
			mode = Ini
		case ".ino":
			mode = Arduino
		case ".inko":
			mode = Inko
		case ".ivy":
			mode = Ivy
		case ".jakt":
			mode = Jakt
		case ".janet":
			mode = Janet
		case ".java":
			mode = Java
		case ".js", ".jsx", ".mjs", ".cjs":
			mode = JavaScript
		case ".ign", ".ipynb", ".json", ".jsonc", ".json5":
			mode = JSON
		case ".kk":
			mode = Koka
		case ".kt", ".kts":
			mode = Kotlin
		case ".log":
			mode = Log
		case ".lua":
			mode = Lua
		case ".ly":
			mode = Lilypond
		case ".odt", ".ods", ".odp", ".odg", ".odf":
			mode = LibreOffice
		case ".m":
			mode = ObjC
		case ".m4":
			mode = M4
		case ".md", ".markdown":
			// Markdown mode
			mode = Markdown
		case ".ml", ".mli":
			mode = OCaml // or standard ML, if the file does not contain ";;"
		case ".mod":
			mode = GoMod // go.mod files
		case ".nim":
			mode = Nim
		case ".nix":
			mode = Nix
		case ".nse":
			mode = Nmap
		case ".nu":
			mode = Nushell
		case ".8o":
			mode = Octo
		case ".odin":
			mode = Odin
		case ".ok":
			mode = Oak
		case ".pas", ".pp", ".lpr":
			mode = ObjectPascal
		case ".php", ".php3", ".php4", ".php5", ".phtml":
			mode = PHP
		case ".pl", ".perl":
			mode = Perl
		case ".plg", ".pro":
			mode = Prolog
		case ".proto":
			mode = Protobuf
		case ".py", ".pyi":
			mode = Python
		case ".pov":
			mode = POV
		case ".mojo", "." + fireEmoji:
			mode = Mojo
		case ".r":
			mode = R
		case ".rb", ".rake", ".gemspec":
			mode = Ruby
		case ".razor":
			mode = XML
		case ".rs":
			mode = Rust
		case ".rst":
			mode = ReStructured // reStructuredText
		case ".rtf":
			mode = RTF
		case ".S", ".asm", ".mac", ".s":
			// Temporary set the mode to Assembly. Go-style Assembly will be detected from the contents.
			mode = Assembly
		case ".inc":
			mode = Assembly // TODO: Could be POV-Ray as well. Detect POV-Ray or Go-style Assembly from the contents.
		case ".sc":
			mode = SuperCollider // TODO: Could be Scheme as well. Detect Scheme from the contents.
		case ".scala":
			mode = Scala
		case ".star", ".starlark":
			mode = Starlark
		case ".rkt", ".sch", ".scm", ".scr", ".scrbl", ".sld", ".sls", ".sps", ".sps7", ".ss":
			mode = Scheme
		case ".swift":
			mode = Swift
		case ".fun", ".sml":
			mode = StandardML
		case ".spec":
			mode = Spec
		case ".sql":
			mode = SQL
		case ".t":
			mode = Terra
		case ".te":
			mode = PolicyLanguage
		case ".tim":
			mode = Tim
		case ".tl":
			mode = Teal
		case ".ts", ".tsx", ".mts", ".cts":
			mode = TypeScript
		case ".wg":
			mode = WordGrinder
		case ".wgsl":
			mode = WGSL
		case ".txt", ".text", ".nfo", ".diz":
			mode = Text
		case ".v":
			mode = V
		case ".xml", ".svg":
			mode = XML
		case ".zig", ".zir", ".zon":
			mode = Zig
		default:
			mode = Blank
		}
	}

	if mode == Blank && ext != strings.ToLower(ext) {
		return Detect(strings.TrimSuffix(filename, ext) + strings.ToLower(ext))
	}

	// If the mode is not set, and there is no extensions
	if mode == Blank && !strings.Contains(baseFilename, ".") {
		if baseFilename == strings.ToUpper(baseFilename) {
			// If the filename is all uppercase and no ".", use mode.Markdown
			mode = Markdown
		} else if len(baseFilename) > 2 && baseFilename[2] == '-' {
			// Could it be a rule-file, that starts with ie. "90-" ?
			if _, err := strconv.Atoi(baseFilename[:2]); err == nil { // success
				// Yes, assume this is a shell-like configuration file
				mode = Config
			}
		}
	}

	return mode
}

// isMakefile checks if the given filename looks like a Makefile, like "Makefile", "Makefile.am" or "GNUmakefile"
func isMakefile(baseFilename string) bool {
	switch baseFilename {
	case "GNUmakefile", "BSDmakefile":
		return true
	}
	for _, name := range []string{"Makefile", "makefile"} {
		if rest, ok := strings.CutPrefix(baseFilename, name); ok && (rest == "" || strings.ContainsRune(".-_", rune(rest[0]))) {
			return true
		}
	}
	return false
}

// isDockerfile checks if the given filename looks like a Dockerfile, like "Dockerfile", "Dockerfile.dev", "app.dockerfile" or "Containerfile"
func isDockerfile(baseFilename string) bool {
	for _, name := range []string{"Dockerfile", "dockerfile", "Containerfile", "containerfile"} {
		if baseFilename == name || strings.HasPrefix(baseFilename, name+".") || strings.HasSuffix(baseFilename, "."+name) {
			return true
		}
	}
	return false
}
