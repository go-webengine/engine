// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"errors"
	"testing"
)

func TestRunStepsAllSucceed(t *testing.T) {
	var calls []int
	err := runSteps(
		func() error { calls = append(calls, 1); return nil },
		func() error { calls = append(calls, 2); return nil },
		func() error { calls = append(calls, 3); return nil },
	)
	if err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
	if len(calls) != 3 || calls[0] != 1 || calls[1] != 2 || calls[2] != 3 {
		t.Fatalf("got calls %v, want [1 2 3]", calls)
	}
}

func TestRunStepsNoSteps(t *testing.T) {
	if err := runSteps(); err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
}

func TestRunStepsStopsAtFirstError(t *testing.T) {
	wantErr := errors.New("boom")
	var calls []int
	err := runSteps(
		func() error { calls = append(calls, 1); return nil },
		func() error { calls = append(calls, 2); return wantErr },
		func() error { calls = append(calls, 3); return nil },
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("got error %v, want %v", err, wantErr)
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 2 {
		t.Fatalf("step 3 ran after step 2 failed: calls %v", calls)
	}
}

func TestRunStepsFirstStepFails(t *testing.T) {
	wantErr := errors.New("first step boom")
	called := false
	err := runSteps(
		func() error { return wantErr },
		func() error { called = true; return nil },
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("got error %v, want %v", err, wantErr)
	}
	if called {
		t.Fatal("second step ran after the first step failed")
	}
}

func TestAssignStepSuccess(t *testing.T) {
	var dst int
	err := assignStep(&dst, func() (int, error) { return 42, nil })()
	if err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
	if dst != 42 {
		t.Fatalf("got dst %d, want 42", dst)
	}
}

func TestAssignStepFailureLeavesDstUntouched(t *testing.T) {
	wantErr := errors.New("call boom")
	dst := 7
	err := assignStep(&dst, func() (int, error) { return 0, wantErr })()
	if !errors.Is(err, wantErr) {
		t.Fatalf("got error %v, want %v", err, wantErr)
	}
	if dst != 7 {
		t.Fatalf("got dst %d, want unchanged 7", dst)
	}
}

func TestAssignStepInRunSteps(t *testing.T) {
	wantErr := errors.New("second step boom")
	var first int
	var second string
	err := runSteps(
		assignStep(&first, func() (int, error) { return 1, nil }),
		assignStep(&second, func() (string, error) { return "", wantErr }),
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("got error %v, want %v", err, wantErr)
	}
	if first != 1 {
		t.Fatalf("got first %d, want 1", first)
	}
	if second != "" {
		t.Fatalf("got second %q, want unchanged empty string", second)
	}
}
