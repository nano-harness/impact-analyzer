package cmd

import (
	"encoding/json"
	"testing"

	"github.com/nano-harness/impact-analyzer/internal/model"
	"github.com/nano-harness/impact-analyzer/internal/testutil"
	"github.com/spf13/cobra"
)

func TestTestCommandJSONOutput(t *testing.T) {
	tests := []struct {
		name         string
		withAffected bool
	}{
		{name: "zero affected tests"},
		{name: "nonzero affected tests", withAffected: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testutil.NewMiniRepo(t)
			repo.WriteFile(t, "app.py", "def value():\n    return 1\n")
			if tt.withAffected {
				repo.WriteFile(t, "test_app.py", "import app\n\ndef test_value():\n    assert app.value() == 1\n")
			}
			repo.Commit(t, "initial")
			repo.WriteFile(t, "app.py", "def value():\n    return 2\n")
			repo.Commit(t, "change value")

			restore := chdir(t, repo.Dir)
			defer restore()
			out := captureStdout(t, func() {
				testDiff = "HEAD~1"
				testUseCoverage = ""
				testPrintCommand = false
				testDepth = 3
				testExclude = nil
				indexDir = t.TempDir()
				format = "json"
				if err := runTest(&cobra.Command{}, nil); err != nil {
					t.Fatal(err)
				}
			})

			var got []*model.Symbol
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("test stdout is not complete JSON: %v\n%s", err, out)
			}
			if !tt.withAffected {
				if got == nil || len(got) != 0 {
					t.Fatalf("affected tests = %#v, want non-nil empty array", got)
				}
				return
			}
			if len(got) == 0 {
				t.Fatal("affected tests is empty, want test_value")
			}
			found := false
			for _, symbol := range got {
				if symbol.Name == "test_value" {
					found = true
				}
			}
			if !found {
				t.Fatalf("affected tests = %v, want test_value", got)
			}
		})
	}
}

func TestTestCommandZeroAffectedTestsText(t *testing.T) {
	repo := testutil.NewMiniRepo(t)
	repo.WriteFile(t, "app.py", "def value():\n    return 1\n")
	repo.Commit(t, "initial")
	repo.WriteFile(t, "app.py", "def value():\n    return 2\n")
	repo.Commit(t, "change value")

	restore := chdir(t, repo.Dir)
	defer restore()
	out := captureStdout(t, func() {
		testDiff = "HEAD~1"
		testUseCoverage = ""
		testPrintCommand = false
		testDepth = 3
		testExclude = nil
		indexDir = t.TempDir()
		format = "text"
		if err := runTest(&cobra.Command{}, nil); err != nil {
			t.Fatal(err)
		}
	})
	if out != "No affected tests found.\n" {
		t.Fatalf("stdout = %q, want friendly empty-result text", out)
	}
}
