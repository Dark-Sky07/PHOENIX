package service

import (
	"bytes"
	"strings"
	"testing"
)

func TestCopyDatabaseImportEnforcesLimitWithoutWritingPastIt(t *testing.T) {
	var dst bytes.Buffer
	if err := copyDatabaseImport(&dst, strings.NewReader("abc"), 3); err != nil {
		t.Fatalf("copy exact limit: %v", err)
	}
	if dst.String() != "abc" {
		t.Fatalf("copied data = %q, want abc", dst.String())
	}

	dst.Reset()
	err := copyDatabaseImport(&dst, strings.NewReader("abcd"), 3)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized import error = %v, want limit error", err)
	}
	if dst.String() != "abcd" {
		t.Fatalf("bounded probe should consume only one byte beyond the limit, got %q", dst.String())
	}
}
