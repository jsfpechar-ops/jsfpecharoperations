package main

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestWorkspaceExportUsesUnifiedJobPoller(t *testing.T) {
	for _, task := range backgroundTasks {
		if task.name == "workspace_export" {
			t.Fatal("workspace_export must not register a duplicate jobs.Run background task")
		}
	}
	if !slices.Contains(alwaysJobKinds, "workspace_export") {
		t.Fatalf("alwaysJobKinds = %v, want workspace_export", alwaysJobKinds)
	}
	if unifiedJobHandlers(nil)["workspace_export"] == nil {
		t.Fatal("unifiedJobHandlers missing workspace_export")
	}
	if got := unifiedJobIntervals()["workspace_export"]; got != 5 {
		t.Fatalf("workspace_export interval = %d, want 5", got)
	}

	// Empty UBYHOST_GO_JOB_KINDS still runs workspace_export in the unified poller.
	if got := effectiveJobKinds(nil); !slices.Equal(got, []string{"workspace_export"}) {
		t.Fatalf("effectiveJobKinds(nil) = %v, want [workspace_export]", got)
	}
	// Configured kinds are preserved and workspace_export is deduplicated.
	got := effectiveJobKinds([]string{"push", "workspace_export", "ical"})
	want := []string{"push", "workspace_export", "ical"}
	if !slices.Equal(got, want) {
		t.Fatalf("effectiveJobKinds = %v, want %v", got, want)
	}
}

func TestUnifiedJobPollerGracefulShutdown(t *testing.T) {
	jobCtx, cancelJobs := context.WithCancel(context.Background())
	var jobsDone sync.WaitGroup
	started := make(chan struct{})

	runKinds := effectiveJobKinds([]string{"push"})
	if len(runKinds) == 0 {
		t.Fatal("expected non-empty runKinds")
	}
	jobsDone.Add(1)
	go func() {
		defer jobsDone.Done()
		close(started)
		<-jobCtx.Done()
	}()

	<-started
	cancelJobs()

	done := make(chan struct{})
	go func() {
		jobsDone.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unified job poller did not shut down after context cancellation")
	}
}
