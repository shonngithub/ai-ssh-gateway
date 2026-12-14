package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

type ExecInput struct {
	Device  string `json:"device"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

type ResultInput struct {
	TaskID string `json:"task_id"`
}

type TaskResult struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Stdout    string `json:"stdout,omitempty"`
	Stderr    string `json:"stderr,omitempty"`
	Truncated bool   `json:"truncated"`
	Message   string `json:"message,omitempty"`
}

type ApprovalView struct {
	TaskID  string `json:"task_id"`
	Client  string `json:"client"`
	Device  string `json:"device"`
	User    string `json:"user"`
	Command string `json:"command"`
	Expires string `json:"expires"`
}

type diagnosticJob struct {
	event     Audit
	result    TaskResult
	device    DeviceConfig
	encrypted []byte
	window    *grant
	timeout   time.Duration
}

type pendingDiagnostic struct {
	job      diagnosticJob
	stop     func() bool
	deadline time.Time
	cancel   context.CancelFunc
}

type diagnosticApproval struct{ device, command string }

const approvalTimeout = time.Minute

func (c *Core) decrypt(alias string, encrypted []byte) (Secret, error) {
	cleartext, err := c.vault.Open(nil, nil, encrypted, vaultAAD(alias))
	if err != nil {
		return Secret{}, errInternal
	}
	defer clear(cleartext)
	var secret Secret
	if err := json.Unmarshal(cleartext, &secret); err != nil {
		return Secret{}, errInternal
	}
	return secret, nil
}

func (c *Core) Exec(ctx context.Context, input ExecInput) (TaskResult, error) {
	result := TaskResult{TaskID: "task_" + GenerateToken()[:32], Status: "DENIED"}
	c.mu.Lock()
	defer c.mu.Unlock()
	client, err := c.client(ctx)
	if err != nil || !client.Enabled {
		return TaskResult{}, errForbidden
	}
	event := Audit{Client: client.ID, TaskID: result.TaskID, Event: "DIAGNOSTIC"}
	window := c.grants[client.ID]
	allowed := window != nil && window.ctx.Err() == nil &&
		slices.Contains(window.devices, input.Device) && slices.Contains(client.Devices, input.Device)
	var device DeviceConfig
	var encrypted []byte
	var command string
	if allowed {
		device, encrypted, err = c.loadDevice(input.Device)
		if err == nil && device.Enabled {
			event.Device = device.Alias
			command = strings.TrimSpace(input.Command)
			event.Command = command
		}
	}
	if input.Timeout == 0 {
		input.Timeout = 30
	}
	if command == "" || input.Timeout < 1 || input.Timeout > 120 || ctx.Err() != nil {
		result.Message = "设备未授权、命令为空或超时参数无效"
		return result, c.storeTask(event, result, true)
	}
	job := diagnosticJob{event, result, device, encrypted, window, time.Duration(input.Timeout) * time.Second}
	key := diagnosticApproval{device.Alias, command}
	if readOnlyCommand(command) || !device.RequireApproval || window.approved[key] {
		if device.RequireApproval && !readOnlyCommand(command) && window.approved[key] {
			job.event.Event = "APPROVAL_REUSED"
		}
		return c.dispatch(job, true)
	}
	for _, entry := range c.pending {
		existing := entry.job
		if existing.window == window && existing.device.Alias == device.Alias && existing.event.Command == command &&
			existing.timeout == job.timeout && time.Now().Before(entry.deadline) {
			return existing.result, nil
		}
	}
	if len(c.pending) >= 100 {
		return TaskResult{}, errBusy
	}
	job.result.Status = "PENDING_APPROVAL"
	if err := c.storeTask(event, job.result, true); err != nil {
		return TaskResult{}, err
	}
	waitTime := c.approvalWait
	if waitTime == 0 {
		waitTime = approvalTimeout
	}
	deadline := minApprovalDeadline(time.Now().Add(waitTime), window.deadline)
	wait, cancel := context.WithDeadline(window.ctx, deadline)
	c.active.Add(1)
	c.pending[result.TaskID] = &pendingDiagnostic{job: job, deadline: deadline, cancel: cancel, stop: context.AfterFunc(wait, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if entry := c.pending[result.TaskID]; entry != nil {
			delete(c.pending, result.TaskID)
			defer c.active.Done()
			defer entry.cancel()
			entry.job.result.Status = "EXPIRED"
			if window.revoked {
				entry.job.result.Status = "CANCELLED"
			} else if deadline.Before(window.deadline) {
				entry.job.result.Status = "DENIED"
				entry.job.result.Message = "审批超时，诊断已自动拒绝"
			}
			entry.job.event.Event = "APPROVAL_END"
			_ = c.storeTask(entry.job.event, entry.job.result, false)
			c.approvalsChanged()
		}
	})}
	c.approvalsChanged()
	return job.result, nil
}

func minApprovalDeadline(deadline, windowDeadline time.Time) time.Time {
	if windowDeadline.Before(deadline) {
		return windowDeadline
	}
	return deadline
}

func (c *Core) approvals() []ApprovalView {
	items := []ApprovalView{}
	for id, entry := range c.pending {
		job := entry.job
		if job.window.ctx.Err() == nil && time.Now().Before(entry.deadline) {
			items = append(items, ApprovalView{id, job.event.Client, job.device.Alias, job.device.User,
				job.event.Command, entry.deadline.UTC().Format(time.RFC3339Nano)})
		}
	}
	return items
}

func (c *Core) decide(id string, approve bool) (TaskResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.pending[id]
	if entry == nil || entry.job.window.ctx.Err() != nil || c.closed || !time.Now().Before(entry.deadline) {
		return TaskResult{}, errNotFound
	}
	job := entry.job
	job.event.Event = "APPROVAL_DECISION"
	if approve {
		result, err := c.dispatch(job, false)
		if err != nil {
			return TaskResult{}, err
		}
		job.result = result
		if job.window.approved == nil {
			job.window.approved = make(map[diagnosticApproval]bool)
		}
		job.window.approved[diagnosticApproval{job.device.Alias, job.event.Command}] = true
	} else {
		job.result.Status = "DENIED"
		if err := c.storeTask(job.event, job.result, false); err != nil {
			return TaskResult{}, err
		}
	}
	delete(c.pending, id)
	entry.stop()
	entry.cancel()
	c.active.Done()
	c.approvalsChanged()
	return job.result, nil
}

func (c *Core) dispatch(job diagnosticJob, newTask bool) (TaskResult, error) {
	if c.closed || job.window.ctx.Err() != nil || job.window != c.grants[job.event.Client] {
		return TaskResult{}, errForbidden
	}
	select {
	case c.slots <- struct{}{}:
	default:
		return TaskResult{}, errBusy
	}
	job.result.Status = "RUNNING"
	if err := c.storeTask(job.event, job.result, newTask); err != nil {
		<-c.slots
		return TaskResult{}, err
	}
	c.active.Add(1)
	go func(job diagnosticJob) {
		defer c.active.Done()
		defer func() { <-c.slots }()
		ctx, cancel := context.WithTimeout(job.window.ctx, job.timeout)
		defer cancel()
		start := time.Now()
		secret, err := c.decrypt(job.device.Alias, job.encrypted)
		if err != nil {
			job.result.Status = "FAILED"
			job.result.Message = errInternal.Error()
		} else {
			job.result = runDiagnostic(ctx, job.result, job.device, secret, job.event.Command)
		}
		job.event.Event = "DIAGNOSTIC_RESULT"
		job.event.Milliseconds = time.Since(start).Milliseconds()
		_ = c.storeTask(job.event, job.result, false)
	}(job)
	return job.result, nil
}

func (c *Core) storeTask(event Audit, result TaskResult, newTask bool) error {
	event.Result = result.Status
	err := c.change(event, func(tx *sql.Tx) error {
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if newTask {
			_, err = tx.Exec("INSERT INTO tasks VALUES (?,?,?,?)", result.TaskID, event.Client, time.Now().Unix(), raw)
		} else {
			_, err = tx.Exec("UPDATE tasks SET result=? WHERE id=?", raw, result.TaskID)
		}
		return err
	})
	if err != nil {
		return errInternal
	}
	return nil
}

func (c *Core) Result(ctx context.Context, input ResultInput) (TaskResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	client, err := c.client(ctx)
	if err != nil || !client.Enabled {
		return TaskResult{}, errForbidden
	}
	var raw []byte
	err = c.db.QueryRow("SELECT result FROM tasks WHERE id=? AND client=? AND ts>=?", input.TaskID, client.ID,
		time.Now().AddDate(0, 0, -30).Unix()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskResult{}, errNotFound
	}
	var result TaskResult
	if err != nil || json.Unmarshal(raw, &result) != nil {
		return TaskResult{}, errInternal
	}
	return result, nil
}
