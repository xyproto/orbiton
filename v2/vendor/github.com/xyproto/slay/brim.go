package slay

import (
	"os"
	"strings"
)

func brimCompiler() string {
	if brim := os.Getenv("BRIM"); brim != "" {
		return brim
	}
	return "brim"
}

func assembleBrimFlags(proj Project, opts BuildOptions) BuildFlags {
	bf := BuildFlags{Compiler: brimCompiler()}
	if opts.Debug {
		bf.CFlags = append(bf.CFlags, "-b")
	}
	for _, ip := range localIncludePaths {
		if fileExists(ip) {
			bf.IncPaths = appendUnique(bf.IncPaths, ip)
		}
	}
	bf.Defines = append(dirDefines(), platformCDefine)
	if proj.HasThreads {
		bf.LDFlags = appendUnique(bf.LDFlags, "-lpthread")
	}
	if proj.HasDlopen {
		bf.LDFlags = appendUnique(bf.LDFlags, "-ldl")
	}
	if proj.HasMathLib {
		bf.LDFlags = appendUnique(bf.LDFlags, "-lm")
	}
	bf.addLibraryFlags(proj, false)
	bf.CFlags = brimFlags(bf.CFlags)
	bf.LDFlags = brimFlags(bf.LDFlags)
	return bf
}

func brimFlags(flags []string) []string {
	var result []string
	for _, f := range flags {
		if dir, ok := strings.CutPrefix(f, "-isystem"); ok && dir != "" {
			result = appendUnique(result, "-I"+dir)
			continue
		}
		for _, prefix := range []string{"-I", "-D", "-U", "-L", "-l", "-Wl,", "-pthread", "-rdynamic", "-b", "-g"} {
			if strings.HasPrefix(f, prefix) {
				result = appendUnique(result, f)
				break
			}
		}
	}
	return result
}
