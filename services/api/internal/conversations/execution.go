package conversations

type ExecutionStatus string

const (
	ExecutionQueued    ExecutionStatus = "queued"
	ExecutionRunning   ExecutionStatus = "running"
	ExecutionCompleted ExecutionStatus = "completed"
	ExecutionFailed    ExecutionStatus = "failed"
	ExecutionCancelled ExecutionStatus = "cancelled"
	ExecutionTimedOut  ExecutionStatus = "timed_out"
)

func CanTransition(from, to ExecutionStatus) bool {
	switch from {
	case ExecutionQueued:
		return to == ExecutionRunning || to == ExecutionCancelled || to == ExecutionFailed || to == ExecutionTimedOut
	case ExecutionRunning:
		return to == ExecutionCompleted || to == ExecutionCancelled || to == ExecutionFailed || to == ExecutionTimedOut
	default:
		return false
	}
}

func IsTerminal(status ExecutionStatus) bool {
	return status == ExecutionCompleted || status == ExecutionFailed || status == ExecutionCancelled || status == ExecutionTimedOut
}
