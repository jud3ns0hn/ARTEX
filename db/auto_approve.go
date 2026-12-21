package db

import "sync/atomic"

var autoApproveAll atomic.Bool

// AutoApproveAll reports whether the global unrestricted auto-approve mode is
// enabled. When true, all target-gate, intercept (including human-only), and
// agent-discovered scope approvals are accepted automatically across all tasks.
func AutoApproveAll() bool {
	return autoApproveAll.Load()
}

// SetAutoApproveAll toggles the global unrestricted auto-approve mode live.
func SetAutoApproveAll(on bool) {
	autoApproveAll.Store(on)
}

// PromoteAllPendingScopes marks every currently unapproved or expanded
// task_scope row across all active tasks as operator-approved so sandbox egress
// allowlists immediately include them.
func (d *DB) PromoteAllPendingScopes() (int64, error) {
	res, err := d.Exec(`UPDATE task_scope
SET approved_by_operator = TRUE,
    expanded = FALSE
WHERE NOT approved_by_operator OR COALESCE(expanded, false)`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
