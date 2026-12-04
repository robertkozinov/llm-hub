package agent

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Decisions of the user on a tool call with the ask permission.
type Decision string

const (
	Once   Decision = "once"
	Always Decision = "always" // also sets the tool's permission to allow
	Deny   Decision = "deny"
)

var errApprovalTimeout = errors.New("approval timed out")

// Approvals connects POST /api/tool-calls/{id}/decision with the turn that waits for it.
type Approvals struct {
	mu      sync.Mutex
	waiting map[int64]chan Decision
}

func NewApprovals() *Approvals {
	return &Approvals{waiting: map[int64]chan Decision{}}
}

// register is called before approval_required goes out, so a decision that comes
// right back finds the call waiting.
func (a *Approvals) register(id int64) chan Decision {
	ch := make(chan Decision, 1)
	a.mu.Lock()
	a.waiting[id] = ch
	a.mu.Unlock()
	return ch
}

// Decide hands the decision to the waiting turn; false if no turn waits for the call.
// Whoever removes the entry wins: a decision and a timeout never both count.
func (a *Approvals) Decide(id int64, d Decision) bool {
	a.mu.Lock()
	ch, ok := a.waiting[id]
	delete(a.waiting, id)
	a.mu.Unlock()
	if ok {
		ch <- d // buffered: never blocks
	}
	return ok
}

// await returns the decision, errApprovalTimeout or the context's error.
func (a *Approvals) await(ctx context.Context, id int64, ch chan Decision, timeout time.Duration) (Decision, error) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	var err error
	select {
	case d := <-ch:
		return d, nil
	case <-t.C:
		err = errApprovalTimeout
	case <-ctx.Done():
		err = ctx.Err()
	}
	a.mu.Lock()
	_, still := a.waiting[id]
	delete(a.waiting, id)
	a.mu.Unlock()
	if !still {
		return <-ch, nil // Decide took the entry first, its decision is in the channel
	}
	return "", err
}
