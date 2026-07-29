package gsbench

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkerGroupCancellationIsBounded(t *testing.T) {
	started := make(chan struct{}, 4)
	group := NewWorkerGroup(context.Background(), 4, func(ctx context.Context, _ int) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	if err := group.SetTarget(4); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		<-started
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := group.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got := group.Snapshot().Active; got != 0 {
		t.Fatalf("active workers = %d", got)
	}
}

func TestWorkerGroupHonorsMaximum(t *testing.T) {
	group := NewWorkerGroup(context.Background(), 2, func(ctx context.Context, _ int) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err := group.SetTarget(3); err == nil {
		t.Fatal("expected maximum worker error")
	}
	_ = group.Stop(context.Background())
}

func TestWorkerGroupBacksOffAfterErrorsInsteadOfSpinning(t *testing.T) {
	var calls atomic.Int64
	first := make(chan struct{})
	group := NewWorkerGroup(context.Background(), 1, func(context.Context, int) error {
		if calls.Add(1) == 1 {
			close(first)
		}
		return errors.New("database rejected workload")
	})
	group.errorBackoff = time.Hour
	if err := group.SetTarget(1); err != nil {
		t.Fatal(err)
	}
	<-first
	time.Sleep(20 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("error loop executed %d times while in backoff, want 1", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := group.Stop(ctx); err != nil {
		t.Fatalf("canceling error backoff did not stop promptly: %v", err)
	}
}

func TestWorkerGroupWaitIdleObservesCanceledWorkersExit(t *testing.T) {
	exiting := make(chan struct{})
	group := NewWorkerGroup(context.Background(), 1, func(ctx context.Context, _ int) error {
		<-ctx.Done()
		time.Sleep(10 * time.Millisecond)
		close(exiting)
		return ctx.Err()
	})
	if err := group.SetTarget(1); err != nil {
		t.Fatal(err)
	}
	for group.Snapshot().Active == 0 {
		time.Sleep(time.Millisecond)
	}
	if err := group.SetTarget(0); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := group.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exiting:
	default:
		t.Fatal("WaitIdle returned before the canceled worker exited")
	}
}
