package proc

import (
	"os"
	"os/exec"
)

// StartQueueWorker re-executes only this binary, without a shell or inherited
// streams. Unlike a tool process, a queued job must outlive the submitting CLI.
// Its provider processes still use the usual cancellable process trees.
func StartQueueWorker(dir, id string) error {
	return startWorker(dir, "queue-worker", id)
}

// StartServiceWorker detaches the per-project team service from its caller.
func StartServiceWorker(dir string) error {
	return startWorker(dir, "service-worker")
}

func startWorker(dir string, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = queueWorkerAttrs()
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap it if the submitting process is a long-lived interactive session.
	go func() { _ = cmd.Wait() }()
	return nil
}
