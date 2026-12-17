package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nano-harness/impact-analyzer/internal/model"
	"github.com/nano-harness/impact-analyzer/internal/testutil"
	"github.com/spf13/cobra"
)

type surfaceCommandOutput struct {
	Added    []*model.Contract `json:"added"`
	Removed  []*model.Contract `json:"removed"`
	Modified []*model.Contract `json:"modified"`
}

func TestSurfaceAndAnalyzeThreeDotUseMergeBase(t *testing.T) {
	repo := testutil.NewMiniRepo(t)
	repo.WriteFile(t, "app.py", flaskAppSource("/shared"))
	repo.Commit(t, "initial")
	mainBranch := repo.Git(t, "branch", "--show-current")
	repo.Git(t, "checkout", "-b", "feature")
	repo.WriteFile(t, "app.py", flaskAppSource("/shared", "/feature-only"))
	repo.Commit(t, "feature route")
	repo.Git(t, "checkout", mainBranch)
	repo.WriteFile(t, "app.py", flaskAppSource("/shared", "/main-only"))
	repo.Commit(t, "main route")
	repo.Git(t, "checkout", "feature")

	assertSurfaceAndAnalyze(t, repo, mainBranch+"...HEAD", []string{"ROUTE /feature-only"}, nil, nil)
}

func TestSurfaceAndAnalyzeRenamesUseOldAndNewPaths(t *testing.T) {
	tests := []struct {
		name       string
		modify     bool
		wantAdded  []string
		wantRemove []string
	}{
		{name: "pure rename"},
		{name: "rename and modify", modify: true, wantAdded: []string{"ROUTE /added"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testutil.NewMiniRepo(t)
			repo.WriteFile(t, "app.py", flaskAppSource("/stable"))
			repo.Commit(t, "initial")
			repo.Rename(t, "app.py", "api.py")
			if tt.modify {
				repo.WriteFile(t, "api.py", flaskAppSource("/stable", "/added"))
			}
			repo.Commit(t, "rename app")

			assertSurfaceAndAnalyze(t, repo, "HEAD~1", tt.wantAdded, tt.wantRemove, nil)
		})
	}
}

func assertSurfaceAndAnalyze(t *testing.T, repo *testutil.MiniRepo, diffRef string, wantAdded, wantRemoved, wantModified []string) {
	t.Helper()
	restore := chdir(t, repo.Dir)
	defer restore()

	t.Run("surface", func(t *testing.T) {
		out := captureStdout(t, func() {
			surfaceDiff = diffRef
			surfaceKinds = nil
			surfaceExtractors = []string{"flask"}
			surfaceMaxTokens = 8000
			format = "json"
			if err := runSurface(&cobra.Command{}, nil); err != nil {
				t.Fatal(err)
			}
		})
		var got surfaceCommandOutput
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("surface stdout is not complete JSON: %v\n%s", err, out)
		}
		assertContractIdentifiers(t, "added", got.Added, wantAdded)
		assertContractIdentifiers(t, "removed", got.Removed, wantRemoved)
		assertContractIdentifiers(t, "modified", got.Modified, wantModified)
	})

	t.Run("analyze", func(t *testing.T) {
		out := captureStdout(t, func() {
			analyzeDiff = diffRef
			analyzeFile = ""
			analyzeDepth = 2
			analyzeExclude = nil
			analyzeNoSurface = false
			analyzeUseCoverage = ""
			analyzeNoTraceContracts = true
			analyzeTraceContractsDepth = 8
			indexDir = t.TempDir()
			format = "json"
			if err := runAnalyze(&cobra.Command{}, nil); err != nil {
				t.Fatal(err)
			}
		})
		var got model.ImpactResult
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("analyze stdout is not complete JSON: %v\n%s", err, out)
		}
		if len(wantAdded)+len(wantRemoved)+len(wantModified) == 0 {
			if got.SurfaceDiff != nil && !got.SurfaceDiff.IsEmpty() {
				t.Fatalf("analyze surface diff = %+v, want empty", got.SurfaceDiff)
			}
			return
		}
		if got.SurfaceDiff == nil {
			t.Fatal("analyze surface diff is nil")
		}
		assertContractIdentifiers(t, "added", got.SurfaceDiff.ContractsAdded, wantAdded)
		assertContractIdentifiers(t, "removed", got.SurfaceDiff.ContractsRemoved, wantRemoved)
		assertContractIdentifiers(t, "modified", got.SurfaceDiff.ContractsModified, wantModified)
	})
}

func assertContractIdentifiers(t *testing.T, label string, contracts []*model.Contract, want []string) {
	t.Helper()
	got := make([]string, 0, len(contracts))
	for _, contract := range contracts {
		got = append(got, contract.Identifier)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s contracts = %v, want %v", label, got, want)
	}
}

func flaskAppSource(routes ...string) string {
	var source strings.Builder
	source.WriteString("from flask import Flask\n\napp = Flask(__name__)\n")
	for i, route := range routes {
		fmt.Fprintf(&source, "\n@app.route(%q)\ndef handler_%d():\n    return %q\n", route, i, route)
	}
	return source.String()
}
