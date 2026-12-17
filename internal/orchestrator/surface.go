package orchestrator

import (
	"fmt"
	"os"

	"github.com/nano-harness/impact-analyzer/internal/contract"
	"github.com/nano-harness/impact-analyzer/internal/diff"
	"github.com/nano-harness/impact-analyzer/internal/model"
)

// startSurfaceContractLoad kicks off surface-diff contract loading (git
// worktree checkout at the base ref plus contract extraction on both sides)
// on a background goroutine. It is a no-op when there is nothing to load.
// The goroutine only sends its result into a buffered channel — it never
// touches orchestrator state — so an abandoned load (run error path) is
// leak- and race-free. Contract extraction batches are serialized against a
// concurrently running contract.BuildIndex by the contract package's batch
// mutex, preserving the astutil parse-cache batch invariant.
func (o *Orchestrator) startSurfaceContractLoad(diffRef string, fileDiffs []*diff.FileDiff) {
	if len(fileDiffs) == 0 || len(contract.All()) == 0 {
		return
	}
	oldFiles, newFiles := surfaceContractFilePaths(fileDiffs)
	repoPath := o.repoPath
	ch := make(chan surfaceLoadResult, 1)
	o.surfaceCh = ch
	go func() {
		baseRef, err := diff.NewGit(repoPath).ResolveDiffBase(diffRef)
		var oldContracts, newContracts []*model.Contract
		if err == nil {
			oldContracts, newContracts, err = contract.LoadContractsForDiffPaths(repoPath, baseRef, oldFiles, newFiles, contract.All())
		}
		ch <- surfaceLoadResult{oldContracts: oldContracts, newContracts: newContracts, err: err}
	}()
}

// addSurfaceDiff computes and adds surface diff to the result
func (o *Orchestrator) addSurfaceDiff(result *model.ImpactResult, diffRef string, fileDiffs []*diff.FileDiff) {
	// This is a best-effort operation - don't fail the entire analysis if it fails

	// Get all registered contract extractors
	extractors := contract.All()
	if len(extractors) == 0 {
		fmt.Fprintf(os.Stderr, "[surface] skip: no extractors registered\n")
		return // No extractors available
	}

	fmt.Fprintf(os.Stderr, "[surface] loading contracts: diffRef=%s, files=%d, extractors=%d\n",
		diffRef, len(fileDiffs), len(extractors))

	// Load contracts from old and new versions, joining the background load
	// started at the beginning of the run when present.
	var oldContracts, newContracts []*model.Contract
	var err error
	if o.surfaceCh != nil {
		res := <-o.surfaceCh
		o.surfaceCh = nil
		oldContracts, newContracts, err = res.oldContracts, res.newContracts, res.err
	} else {
		var baseRef string
		baseRef, err = diff.NewGit(o.repoPath).ResolveDiffBase(diffRef)
		if err == nil {
			oldFiles, newFiles := surfaceContractFilePaths(fileDiffs)
			oldContracts, newContracts, err = contract.LoadContractsForDiffPaths(o.repoPath, baseRef, oldFiles, newFiles, extractors)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[surface] LoadContractsForDiff failed: %v\n", err)
		return
	}
	fmt.Fprintf(os.Stderr, "[surface] loaded: old=%d, new=%d\n", len(oldContracts), len(newContracts))

	// Compute diff
	contractDiff, err := contract.ComputeDiff(oldContracts, newContracts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[surface] ComputeDiff failed: %v\n", err)
		return
	}

	// Only add if there are actual changes
	if contractDiff.IsEmpty() {
		fmt.Fprintf(os.Stderr, "[surface] diff is empty (no changes detected)\n")
		return
	}

	fmt.Fprintf(os.Stderr, "[surface] diff non-empty: added=%d, removed=%d, modified=%d -> set on result\n",
		len(contractDiff.ContractsAdded), len(contractDiff.ContractsRemoved), len(contractDiff.ContractsModified))
	result.SurfaceDiff = contractDiff

	// Link contracts to causing changes (reverse direction)
	o.linkContractsToChanges(result)
}

func surfaceContractFilePaths(fileDiffs []*diff.FileDiff) (oldFiles, newFiles []string) {
	oldFiles = make([]string, 0, len(fileDiffs))
	newFiles = make([]string, 0, len(fileDiffs))
	for _, fileDiff := range fileDiffs {
		if fileDiff == nil {
			continue
		}
		oldFiles = append(oldFiles, fileDiff.OldPath)
		newFiles = append(newFiles, fileDiff.NewPath)
	}
	return oldFiles, newFiles
}

// linkContractsToChanges performs reverse linking: for each contract in SurfaceDiff,
// populate CausingChanges based on the forward AffectedContracts in each ChangeImpact
func (o *Orchestrator) linkContractsToChanges(result *model.ImpactResult) {
	if result.SurfaceDiff == nil || len(result.Changes) == 0 {
		return
	}

	verbose := os.Getenv("IMPACT_VERBOSE") != ""

	// Build a map: contract identifier -> causing symbols
	contractToCauses := make(map[string][]*model.Symbol)

	for _, changeImpact := range result.Changes {
		if changeImpact.Change == nil || changeImpact.Change.Symbol == nil {
			continue
		}
		changeSym := changeImpact.Change.Symbol

		for _, affectedContract := range changeImpact.AffectedContracts {
			if affectedContract.Contract == nil {
				continue
			}
			contractID := affectedContract.Contract.Identifier
			contractToCauses[contractID] = append(contractToCauses[contractID], changeSym)
		}
	}

	// Apply to Modified and Removed contracts in SurfaceDiff
	for _, contract := range result.SurfaceDiff.ContractsModified {
		if causes, ok := contractToCauses[contract.Identifier]; ok {
			contract.CausingChanges = causes
			if verbose {
				fmt.Fprintf(os.Stderr, "[surface] Contract %s caused by %d change(s)\n",
					contract.Identifier, len(causes))
			}
		}
	}

	for _, contract := range result.SurfaceDiff.ContractsRemoved {
		if causes, ok := contractToCauses[contract.Identifier]; ok {
			contract.CausingChanges = causes
			if verbose {
				fmt.Fprintf(os.Stderr, "[surface] Contract %s caused by %d change(s)\n",
					contract.Identifier, len(causes))
			}
		}
	}
}
