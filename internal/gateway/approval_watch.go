package gateway

import "context"

type ApprovalSnapshot struct {
	Revision uint64         `json:"revision"`
	Items    []ApprovalView `json:"items"`
}

// approvalsChanged runs under c.mu.
func (c *Core) approvalsChanged() {
	c.approvalRevision++
	if c.approvalChanged != nil {
		close(c.approvalChanged)
		c.approvalChanged = nil
	}
}

func (c *Core) WaitApprovals(ctx context.Context, revision uint64) ApprovalSnapshot {
	c.mu.Lock()
	if c.approvalRevision == revision && !c.closed && ctx.Err() == nil {
		if c.approvalChanged == nil {
			c.approvalChanged = make(chan struct{})
		}
		changed := c.approvalChanged
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	return ApprovalSnapshot{c.approvalRevision, c.approvals()}
}
