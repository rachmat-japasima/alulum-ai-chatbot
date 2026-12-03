package conversations

import "testing"

func TestExecutionStateTransitions(t *testing.T) {
	valid := [][2]ExecutionStatus{
		{ExecutionQueued, ExecutionRunning},
		{ExecutionRunning, ExecutionCompleted},
		{ExecutionRunning, ExecutionFailed},
		{ExecutionRunning, ExecutionCancelled},
		{ExecutionRunning, ExecutionTimedOut},
	}
	for _, pair := range valid {
		if !CanTransition(pair[0], pair[1]) {
			t.Fatalf("expected %s -> %s to be valid", pair[0], pair[1])
		}
	}
	if CanTransition(ExecutionCompleted, ExecutionRunning) || CanTransition(ExecutionFailed, ExecutionCompleted) || CanTransition(ExecutionQueued, ExecutionCompleted) {
		t.Fatal("terminal or skipped transitions must be rejected")
	}
}
