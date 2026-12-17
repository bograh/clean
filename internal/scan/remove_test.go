package scan

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// writer keeps creating files in dir (recreating dir if needed) until stop
// is closed, mimicking a build that downloads into a cache during cleanup.
func writer(dir string, stop <-chan struct{}, wrote *atomic.Int64) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			os.MkdirAll(filepath.Join(dir, "mod@v"+strconv.Itoa(i%50)), 0o755)
			if os.WriteFile(filepath.Join(dir, "mod@v"+strconv.Itoa(i%50), "f"+strconv.Itoa(i)), nil, 0o444) == nil {
				wrote.Add(1)
			}
		}
	}()
	return done
}

func withBackoff(t *testing.T, d time.Duration) {
	old := removeBackoff
	removeBackoff = d
	t.Cleanup(func() { removeBackoff = old })
}

func TestForceRemoveRetriesPastBriefWriter(t *testing.T) {
	withBackoff(t, 200*time.Millisecond)
	dir := filepath.Join(t.TempDir(), "cache")
	write(t, filepath.Join(dir, "old/file"), 10)

	stop := make(chan struct{})
	var wrote atomic.Int64
	done := writer(dir, stop, &wrote)
	for wrote.Load() < 100 { // make sure the race is on before deleting
		time.Sleep(time.Millisecond)
	}
	time.AfterFunc(100*time.Millisecond, func() { close(stop) })

	err := forceRemove(dir)
	<-done
	if err != nil {
		t.Fatalf("forceRemove: %v", err)
	}
	if exists(dir) {
		t.Fatal("dir still exists")
	}
}

func TestForceRemoveReportsPersistentWriter(t *testing.T) {
	withBackoff(t, 20*time.Millisecond)
	dir := filepath.Join(t.TempDir(), "cache")
	write(t, filepath.Join(dir, "old/file"), 10)

	stop := make(chan struct{})
	var wrote atomic.Int64
	done := writer(dir, stop, &wrote)
	for wrote.Load() < 100 {
		time.Sleep(time.Millisecond)
	}
	err := forceRemove(dir)
	close(stop)
	<-done

	// The writer may lose the race now and then and let a delete through;
	// what must never happen is the raw "directory not empty" error.
	if err == nil {
		t.Skip("writer never won the race on this machine")
	}
	var cw *ConcurrentWriteError
	if !errors.As(err, &cw) {
		t.Fatalf("got %T %v, want ConcurrentWriteError", err, err)
	}
	if !isNotEmpty(errors.Unwrap(err)) {
		t.Errorf("underlying error not preserved: %v", errors.Unwrap(err))
	}
	if forceRemove(dir) != nil || exists(dir) {
		t.Error("removal should succeed once the writer stops")
	}
}
