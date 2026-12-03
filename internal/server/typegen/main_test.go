package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTypesAreCurrent(t *testing.T) {
	want, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("../../..", output))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; run: make generate (%v)", output, err)
	}
}
