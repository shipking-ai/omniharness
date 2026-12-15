package orchestrator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omniharness/internal/task"
	"omniharness/internal/testutil"
)

// Plan mode must finish as a plan even when build/test checks would fail: the
// mode deliberately does not touch the tree, so those checks must not run.
func TestReadOnlyModeSkipsBuildVerification(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x_test.go"),
		[]byte("package example\n\nimport \"testing\"\n\nfunc TestAlwaysFails(t *testing.T) { t.Fatal(\"boom\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := testutil.NewFakeOmniRoute(t, testutil.FakeStep{Content: "Here is the plan."})
	fake.ActAndAnswer = false
	o, store, _ := newOrchestrator(t, fake, dir)

	spec := task.Spec{Prompt: "Fix the typo in README.md.", CWD: dir, SessionID: "s1", Mode: task.ModePlan}
	if !(&task.Analyzer{RepoRoot: dir}).Analyze(task.Spec{Prompt: spec.Prompt, CWD: dir}).ModifiesFiles {
		t.Fatal("test prompt is not detected as modifying files; the read-only override would be untested")
	}
	tsk, err := runTask(t, o, "s1", spec)
	if err != nil {
		t.Fatalf("plan-mode task failed on build checks: %v", err)
	}
	if tsk.Status != task.StatusCompleted {
		t.Fatalf("status = %s, error = %s", tsk.Status, tsk.Error)
	}
	if tsk.Profile.ModifiesFiles {
		t.Fatal("plan-mode profile still claims the task modifies files")
	}
	if tsk.Result == nil || !strings.Contains(tsk.Result.Output, "Here is the plan.") {
		t.Fatalf("result = %+v, want the plan text", tsk.Result)
	}
	evaluations, err := store.EvaluationsForTask(tsk.ID)
	if err == nil && len(evaluations) > 0 {
		t.Fatalf("plan mode ran evaluators: %+v", evaluations)
	}
}
