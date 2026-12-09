package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAutoBuildSkipsMakefileForBrim(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.b"), []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	makefile := "run: built\n\nbuilt:\n\ttouch built\n\n.PHONY: run\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(orig) })

	attempted, err := tryAutoBuild()
	if err != nil {
		t.Fatal(err)
	}
	if attempted {
		t.Error("Brim projects should fall back to slay instead of running the Makefile")
	}
	if _, err := os.Stat(filepath.Join(dir, "built")); !os.IsNotExist(err) {
		t.Error("the Makefile should not have been run")
	}
}
