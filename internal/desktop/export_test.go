package desktop

// SetRunningForTest exposes isRunning for unit tests in desktop_test package.
func (a *DesktopApp) SetRunningForTest(running bool) {
	a.cancelMu.Lock()
	defer a.cancelMu.Unlock()
	a.isRunning = running
}

// ClearAuditForTest resets the lazy audit logger to nil under auditMu for concurrency tests.
func (a *DesktopApp) ClearAuditForTest() {
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	a.audit = nil
}
